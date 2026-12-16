package auth

import (
	"testing"
	"time"
)

func TestTOTPGenerateAndVerify(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	now := time.Unix(1700000000, 0).UTC()
	code, err := GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatalf("generate code: %v", err)
	}
	if !VerifyTOTPCode(secret, code, now) {
		t.Fatalf("expected valid code %q at current step", code)
	}
	if !VerifyTOTPCode(secret, code, now.Add(25*time.Second)) {
		t.Fatalf("expected code %q within +/-1 skew window", code)
	}
	if VerifyTOTPCode(secret, code, now.Add(90*time.Second)) {
		t.Fatalf("expected code %q to expire after >1 step", code)
	}
	if VerifyTOTPCode(secret, "00000a", now) {
		t.Fatal("expected non-numeric code to be rejected")
	}

	uri := BuildTOTPURI("Nodos", "admin@reynaldirafi.my.id", secret)
	if uri == "" {
		t.Fatal("expected non-empty otpauth URI")
	}
}

func TestScopedTokens(t *testing.T) {
	tm := NewTokenManager([]byte("0123456789abcdef0123456789abcdef"))
	pendingTok, err := tm.SignScopedToken("u1", "a@b.com", "Owner", "owner", ScopeTOTPPending, time.Minute)
	if err != nil {
		t.Fatalf("sign pending token: %v", err)
	}
	claims, err := tm.VerifyToken(pendingTok)
	if err != nil {
		t.Fatalf("verify pending token: %v", err)
	}
	if claims.Scope != ScopeTOTPPending {
		t.Fatalf("expected scope %q, got %q", ScopeTOTPPending, claims.Scope)
	}
}
