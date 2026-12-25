package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpDigits = 6
	totpPeriod = 30
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a random 160-bit Base32 secret suitable for authenticator apps.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32NoPad.EncodeToString(buf), nil
}

// BuildTOTPURI constructs an otpauth:// URI for authenticator app enrollment.
func BuildTOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the 6-digit RFC 6238 code for a given Base32 secret and timestamp.
func GenerateTOTPCode(secret string, at time.Time) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(strings.ReplaceAll(secret, " ", "")))
	key, err := base32NoPad.DecodeString(normalized)
	if err != nil {
		return "", err
	}
	counter := uint64(at.Unix() / totpPeriod)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	otp := binCode % 1000000
	return fmt.Sprintf("%06d", otp), nil
}

// VerifyTOTPCode validates a 6-digit TOTP code with a +/-1 step (30s) clock skew window.
func VerifyTOTPCode(secret, code string, now time.Time) bool {
	_, ok := VerifyTOTPStep(secret, code, now)
	return ok
}

// VerifyTOTPStep is VerifyTOTPCode that also returns which 30-second step matched, so a caller can
// refuse a code that was already used.
func VerifyTOTPStep(secret, code string, now time.Time) (step int64, ok bool) {
	trimmed := strings.TrimSpace(code)
	if !IsTOTPFormat(trimmed) {
		return 0, false
	}
	for _, delta := range []time.Duration{-totpPeriod * time.Second, 0, totpPeriod * time.Second} {
		at := now.Add(delta)
		expected, err := GenerateTOTPCode(secret, at)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(trimmed), []byte(expected)) == 1 {
			return at.Unix() / totpPeriod, true
		}
	}
	return 0, false
}

// IsTOTPFormat reports whether code looks like an authenticator code (six digits).
func IsTOTPFormat(code string) bool {
	if len(code) != totpDigits {
		return false
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no look-alikes (i l o 0 1)

// GenerateRecoveryCodes returns n one-time codes shaped like "abcde-fghjk".
func GenerateRecoveryCodes(n int) ([]string, error) {
	out := make([]string, 0, n)
	for len(out) < n {
		var b strings.Builder
		for b.Len() < 11 {
			if b.Len() == 5 {
				b.WriteByte('-')
				continue
			}
			var r [1]byte
			if _, err := rand.Read(r[:]); err != nil {
				return nil, err
			}
			// Rejection sampling keeps every character equally likely.
			if limit := 256 - 256%len(recoveryAlphabet); int(r[0]) < limit {
				b.WriteByte(recoveryAlphabet[int(r[0])%len(recoveryAlphabet)])
			}
		}
		out = append(out, b.String())
	}
	return out, nil
}

// NormalizeRecoveryCode accepts a code typed with any case, spaces, or without the dash.
// It returns "" when the input cannot be a recovery code.
func NormalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, ch := range strings.ToLower(code) {
		switch {
		case ch == '-' || ch == ' ':
		case strings.ContainsRune(recoveryAlphabet, ch):
			b.WriteRune(ch)
		default:
			return ""
		}
	}
	if b.Len() != 10 {
		return ""
	}
	return b.String()[:5] + "-" + b.String()[5:]
}
