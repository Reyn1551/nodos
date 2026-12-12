package crypto

import (
	"bytes"
	"testing"
)

func TestVaultEncryptDecrypt(t *testing.T) {
	dir := t.TempDir()
	v, err := LoadOrCreateVault(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateVault: %v", err)
	}

	plain := "postgres://nodos:super_secret_password@10.0.0.5:5432/prod"
	enc, err := v.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if enc == plain {
		t.Fatal("ciphertext must differ from plaintext")
	}

	dec, err := v.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if dec != plain {
		t.Fatalf("got %q want %q", dec, plain)
	}

	// Reloading from same dataDir must load the same key
	v2, err := LoadOrCreateVault(dir)
	if err != nil {
		t.Fatalf("reload vault: %v", err)
	}
	if !bytes.Equal(v.SigningKey(), v2.SigningKey()) {
		t.Fatal("reloaded signing key differs")
	}
	dec2, err := v2.Decrypt(enc)
	if err != nil || dec2 != plain {
		t.Fatalf("decrypt after reload failed: %v", err)
	}
}

func TestTokenGenerationAndHash(t *testing.T) {
	tok, err := GenerateToken("ndk_live_", 16)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if len(tok) <= len("ndk_live_") {
		t.Fatalf("token too short: %q", tok)
	}
	h1 := HashToken(tok)
	h2 := HashToken(tok)
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("unexpected SHA-256 hash: %q", h1)
	}
}

func TestVaultSubkeyDomainSeparation(t *testing.T) {
	v, err := LoadOrCreateVault(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrCreateVault: %v", err)
	}

	aesKey := v.DeriveSubkey("nodos-vault-aes-v1")
	jwtKey := v.SigningKey()
	otherKey := v.DeriveSubkey("nodos-other-v1")

	if len(aesKey) != 32 || len(jwtKey) != 32 || len(otherKey) != 32 {
		t.Fatalf("expected 32-byte derived subkeys, got %d/%d/%d", len(aesKey), len(jwtKey), len(otherKey))
	}
	if bytes.Equal(aesKey, jwtKey) {
		t.Fatal("AES key and JWT signing key must be domain-separated")
	}
	if !bytes.Equal(jwtKey, v.DeriveSubkey("nodos-jwt-hmac-v1")) {
		t.Fatal("SigningKey must deterministically match nodos-jwt-hmac-v1 derivation")
	}
	if bytes.Equal(aesKey, otherKey) || bytes.Equal(jwtKey, otherKey) {
		t.Fatal("distinct labels must derive distinct subkeys")
	}

	// Returned SigningKey copy must not mutate internal vault keys.
	jwtKey[0] ^= 0xFF
	if bytes.Equal(jwtKey, v.SigningKey()) {
		t.Fatal("SigningKey must return an isolated copy")
	}
}
