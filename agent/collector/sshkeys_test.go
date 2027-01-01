package collector

import (
	"os"
	"path/filepath"
	"testing"
)

// A throwaway public key and its fingerprint from `ssh-keygen -lf`.
const (
	testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICKWTo0UtwAfIzbppozzbxTfXKD7B1V0d7AmT1cKJGjh"
	testFP  = "SHA256:gfTTCMW2oJETvchtySqPVPQaK2rDGtcRZk3YsxAUpHE"
)

func TestParseAuthorizedKeys(t *testing.T) {
	raw := "# laptop\n" + testKey + " me@laptop\n" +
		`from="10.0.0.1",command="echo ssh-ed25519 hi" ` + testKey + "\n" +
		"ssh-rsa not-base64 x\nssh-rsa AAAAC3NzaC1lZDI1NTE5AAAA wrong type\n\n"
	keys := parseAuthorizedKeys([]byte(raw))
	if len(keys) != 2 {
		t.Fatalf("want 2 keys, got %+v", keys)
	}
	if keys[0].Fingerprint != testFP || keys[0].Comment != "me@laptop" || keys[0].Type != "ssh-ed25519" || keys[1].Fingerprint != testFP {
		t.Fatalf("%+v", keys)
	}
}

func TestSampleSSHKeys(t *testing.T) {
	root := t.TempDir()
	t.Setenv("NODOS_HOST_ROOT", root)
	dir := filepath.Join(root, "root", ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "authorized_keys"), []byte(testKey+" a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	passwd := "root:x:0:0:root:/root:/bin/bash\nwww:x:33:33::/var/www:/usr/sbin/nologin\ndev:x:1000:1000::/home/dev:/bin/bash\n"
	if !filepath.IsAbs("/root") {
		t.Skip("needs Linux paths")
	}
	keys, ok := sampleSSHKeys(passwd)
	if !ok || len(keys) != 1 || keys[0].User != "root" {
		t.Fatalf("%+v %v", keys, ok)
	}
	// Something that is not a regular file could block the agent, and the list is then incomplete.
	if err := os.MkdirAll(filepath.Join(root, "home", "dev", ".ssh", "authorized_keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := sampleSSHKeys(passwd); ok {
		t.Fatal("an unreadable key file must mark the list as incomplete")
	}
}
