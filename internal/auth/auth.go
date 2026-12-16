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
}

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

// TokenManager signs and verifies stateless HMAC-SHA256 session tokens.
type TokenManager struct {
	secret []byte
}

func NewTokenManager(secret []byte) *TokenManager {
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &TokenManager{secret: cp}
}

func (m *TokenManager) SignToken(userID, email, name, role string, ttl time.Duration) (string, error) {
	return m.SignScopedToken(userID, email, name, role, ScopeSession, ttl)
}

func (m *TokenManager) SignScopedToken(userID, email, name, role, scope string, ttl time.Duration) (string, error) {
	claims := Claims{
		UserID: userID,
		Email:  email,
		Name:   name,
		Role:   role,
		Scope:  scope,
		Exp:    time.Now().Add(ttl).Unix(),
	}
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

// ExtractToken reads Bearer header, query param (for WebSocket), or session cookie.
func ExtractToken(r *http.Request) string {
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}
	if q := r.URL.Query().Get("token"); q != "" {
		return q
	}
	if c, err := r.Cookie("nodos_token"); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// Middleware enforces valid user session authentication on HTTP routes.
func Middleware(tm *TokenManager) func(http.Handler) http.Handler {
	return middlewareWithScopes(tm, false)
}

// WSMiddleware allows either full session tokens or short-lived ws_live tickets on WebSocket routes.
func WSMiddleware(tm *TokenManager) func(http.Handler) http.Handler {
	return middlewareWithScopes(tm, true)
}

func middlewareWithScopes(tm *TokenManager, allowWSLive bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok := ExtractToken(r)
			if tok == "" {
				writeAuthErr(w, http.StatusUnauthorized, "authentication required")
				return
			}
			claims, err := tm.VerifyToken(tok)
			if err != nil {
				writeAuthErr(w, http.StatusUnauthorized, "invalid or expired session")
				return
			}
			isSession := claims.Scope == "" || claims.Scope == ScopeSession
			isWSTicket := allowWSLive && claims.Scope == ScopeWSLive
			if !isSession && !isWSTicket {
				writeAuthErr(w, http.StatusUnauthorized, "invalid token scope")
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
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
