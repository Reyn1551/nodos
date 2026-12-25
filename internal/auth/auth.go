package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

type contextKey string

const userContextKey contextKey = "nodos_user"

const (
	ScopeSession     = "session"
	ScopeTOTPPending = "totp_pending"
	ScopeWSLive      = "ws_live"
)

// Claims holds verified user session claims.
type Claims struct {
	UserID string `json:"uid"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Scope  string `json:"scope,omitempty"`
	Exp    int64  `json:"exp"`

	// SessionID names the server-side session row. Deleting that row makes the token useless.
	SessionID string `json:"sid,omitempty"`
}

// SessionChecker confirms that the session behind the claims is still alive and refreshes the
// claims (role, email) from the current account. It returns an error when the session is gone.
type SessionChecker func(ctx context.Context, claims *Claims) error

// HashPassword hashes a password using scrypt with a random 16-byte salt.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	derived, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$16384$8$1$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(derived)), nil
}

// VerifyPassword validates a password against an encoded scrypt hash.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[5])
	if err != nil {
		return false
	}
	derived, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derived, expected) == 1
}

// TokenManager signs and verifies HMAC-SHA256 tokens.
type TokenManager struct {
	secret []byte
}

func NewTokenManager(secret []byte) *TokenManager {
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &TokenManager{secret: cp}
}

// SignScopedToken signs a token that is not tied to a session, such as a 2FA challenge.
func (m *TokenManager) SignScopedToken(userID, email, name, role, scope string, ttl time.Duration) (string, error) {
	return m.Sign(Claims{UserID: userID, Email: email, Name: name, Role: role, Scope: scope}, ttl)
}

// Sign signs claims that expire after ttl.
func (m *TokenManager) Sign(claims Claims, ttl time.Duration) (string, error) {
	claims.Exp = time.Now().Add(ttl).Unix()
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := m.sign(payload)
	return payload + "." + sig, nil
}

func (m *TokenManager) VerifyToken(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed token")
	}
	expectedSig := m.sign(parts[0])
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expectedSig)) != 1 {
		return nil, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	if time.Now().Unix() > claims.Exp {
		return nil, errors.New("token expired")
	}
	return &claims, nil
}

func (m *TokenManager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func WithUser(ctx context.Context, claims *Claims) context.Context {
	return context.WithValue(ctx, userContextKey, claims)
}

func UserFromContext(ctx context.Context) *Claims {
	v, _ := ctx.Value(userContextKey).(*Claims)
	return v
}

func bearerToken(r *http.Request) string {
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}
	return ""
}

// Middleware enforces a live user session on HTTP routes. Tokens are read from the Authorization
// header only, because URLs end up in proxy logs and browser history.
func Middleware(tm *TokenManager, check SessionChecker) func(http.Handler) http.Handler {
	return middlewareWithScopes(tm, check, false)
}

// WSMiddleware guards WebSocket routes. Browsers cannot set headers on a WebSocket, so it also
// accepts ?token= holding a short-lived ws_live ticket; full session tokens are refused there.
func WSMiddleware(tm *TokenManager, check SessionChecker) func(http.Handler) http.Handler {
	return middlewareWithScopes(tm, check, true)
}

func middlewareWithScopes(tm *TokenManager, check SessionChecker, allowWSLive bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok, fromQuery := bearerToken(r), false
			if tok == "" && allowWSLive {
				tok, fromQuery = r.URL.Query().Get("token"), true
			}
			if tok == "" {
				writeAuthErr(w, http.StatusUnauthorized, "authentication required")
				return
			}
			claims, err := tm.VerifyToken(tok)
			if err != nil {
				writeAuthErr(w, http.StatusUnauthorized, "invalid or expired session")
				return
			}
			isSession := !fromQuery && (claims.Scope == "" || claims.Scope == ScopeSession)
			isWSTicket := allowWSLive && claims.Scope == ScopeWSLive
			if !isSession && !isWSTicket {
				writeAuthErr(w, http.StatusUnauthorized, "invalid token scope")
				return
			}
			if claims.SessionID == "" || check(r.Context(), claims) != nil {
				writeAuthErr(w, http.StatusUnauthorized, "invalid or expired session")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), claims)))
		})
	}
}

// RequireRole checks whether the authenticated user holds one of the allowed RBAC roles.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		allowed[strings.ToLower(r)] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := UserFromContext(r.Context())
			if claims == nil {
				writeAuthErr(w, http.StatusUnauthorized, "authentication required")
				return
			}
			if _, ok := allowed[strings.ToLower(claims.Role)]; !ok {
				writeAuthErr(w, http.StatusForbidden, "insufficient role permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeAuthErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"error": msg}
	if status == http.StatusUnauthorized {
		// Tells the dashboard to sign out, as opposed to a 401 for a mistyped current password.
		body["code"] = CodeSessionInvalid
	}
	_ = json.NewEncoder(w).Encode(body)
}

// CodeSessionInvalid marks a 401 that means "sign in again".
const CodeSessionInvalid = "session_invalid"
