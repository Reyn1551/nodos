package security

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateHTTPURL(t *testing.T) {
	blockedPublic := []string{
		"",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"http://user:pass@1.1.1.1/health",
		"http://169.254.169.254/latest/meta-data/",
		"http://127.0.0.1:8080/health",
		"http://localhost:8080/health",
		"http://10.0.0.5/internal",
		"http://172.16.0.1/metrics",
		"http://192.168.1.1/admin",
		"http://[::1]/",
		"https://1.1.1.1/bad\nheader",
	}
	for _, raw := range blockedPublic {
		if _, err := ValidateHTTPURL(raw, false); err == nil {
			t.Fatalf("expected URL %q to be blocked when allowPrivate=false", raw)
		}
	}

	if _, err := ValidateHTTPURL("https://1.1.1.1/health", false); err != nil {
		t.Fatalf("expected public IP URL to succeed, got: %v", err)
	}

	if _, err := ValidateHTTPURL("http://127.0.0.1:8080/health", true); err != nil {
		t.Fatalf("expected loopback URL to succeed when allowPrivate=true, got: %v", err)
	}
	if _, err := ValidateHTTPURL("http://169.254.169.254/latest/meta-data/", true); err == nil {
		t.Fatalf("expected cloud metadata IP 169.254.169.254 to remain blocked even when allowPrivate=true")
	}
}

func TestValidateIdentifiersAndArgs(t *testing.T) {
	for _, okID := range []string{"abc123def456", "web_app-1.0"} {
		if err := ValidateContainerID(okID); err != nil {
			t.Fatalf("expected valid container ID %q, got %v", okID, err)
		}
	}
	for _, badID := range []string{"", "../etc", "--privileged", "a;id", "foo..bar", strings.Repeat("a", 129)} {
		if err := ValidateContainerID(badID); err == nil {
			t.Fatalf("expected invalid container ID %q to fail", badID)
		}
	}

	if n, err := ValidateTailLines(""); err != nil || n != 120 {
		t.Fatalf("expected empty tail -> 120, got %d, %v", n, err)
	}
	if n, err := ValidateTailLines("250"); err != nil || n != 250 {
		t.Fatalf("expected tail 250, got %d, %v", n, err)
	}
	for _, badTail := range []string{"0", "-1", "5001", "10;rm"} {
		if _, err := ValidateTailLines(badTail); err == nil {
			t.Fatalf("expected invalid tail %q to fail", badTail)
		}
	}

	for _, okUnit := range []string{"nodos-agent.service", "worker@1.service"} {
		if err := ValidateUnitName(okUnit); err != nil {
			t.Fatalf("expected valid unit %q, got %v", okUnit, err)
		}
	}
	for _, badUnit := range []string{"", "foo..bar", "foo;id", "-unit"} {
		if err := ValidateUnitName(badUnit); err == nil {
			t.Fatalf("expected invalid unit %q to fail", badUnit)
		}
	}

	if err := ValidateDBArg("", false); err != nil {
		t.Fatalf("optional empty db arg should succeed: %v", err)
	}
	if err := ValidateDBArg("", true); err == nil {
		t.Fatal("required empty db arg should fail")
	}
	for _, badArg := range []string{"-h", "--host=evil", "db;drop", "db\nselect", strings.Repeat("x", 257)} {
		if err := ValidateDBArg(badArg, false); err == nil {
			t.Fatalf("expected invalid db arg %q to fail", badArg)
		}
	}
}

func TestValidateComposeAndBackupPaths(t *testing.T) {
	base := t.TempDir()
	allowedRoot := filepath.Join(base, "apps")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(allowedRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODOS_COMPOSE_ROOTS", allowedRoot)

	goodCompose := filepath.Join(allowedRoot, "docker-compose.yml")
	if clean, err := ValidateComposePath(goodCompose); err != nil || clean != goodCompose {
		t.Fatalf("expected allowed compose path %q, got %q, %v", goodCompose, clean, err)
	}

	// Symlink escaping allowed root must fail.
	escapeLink := filepath.Join(allowedRoot, "escaped")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		// Windows needs Developer Mode or admin rights to create symlinks.
		t.Logf("skipping symlink escape assertion on windows: %v", err)
	} else if _, err := ValidateComposePath(filepath.Join(escapeLink, "docker-compose.yml")); err == nil {
		t.Fatal("expected escaping compose symlink to be rejected")
	}

	for _, badCompose := range []string{
		"docker-compose.yml",
		filepath.Join(allowedRoot, "secrets.env"),
		filepath.Join(outsideDir, "docker-compose.yml"),
		filepath.Join(allowedRoot, "..", "outside", "docker-compose.yml"),
	} {
		if _, err := ValidateComposePath(badCompose); err == nil {
			t.Fatalf("expected compose path %q to be rejected", badCompose)
		}
	}

	backupDir := filepath.Join(base, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realBackup := filepath.Join(backupDir, "app.sql.gz")
	if err := os.WriteFile(realBackup, []byte("gz"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ValidateBackupPath(realBackup, []string{backupDir}); err != nil || got != realBackup {
		t.Fatalf("expected valid backup path, got %q, %v", got, err)
	}

	outsideBackup := filepath.Join(outsideDir, "evil.sql.gz")
	_ = os.WriteFile(outsideBackup, []byte("gz"), 0o600)
	backupEscape := filepath.Join(backupDir, "link.sql.gz")
	_ = os.Symlink(outsideBackup, backupEscape)

	for _, badBackup := range []string{
		"",
		"relative.sql.gz",
		filepath.Join(backupDir, "notgz.sql"),
		outsideBackup,
		backupEscape,
	} {
		if _, err := ValidateBackupPath(badBackup, []string{backupDir}); err == nil {
			t.Fatalf("expected backup path %q to be rejected", badBackup)
		}
	}
}

func TestSanitizePublicHost(t *testing.T) {
	for _, okHost := range []string{"nodos.example.com", "127.0.0.1:8080", "[::1]:8443"} {
		if _, err := SanitizePublicHost(okHost); err != nil {
			t.Fatalf("expected host %q to be valid, got %v", okHost, err)
		}
	}
	for _, badHost := range []string{"", "evil.com/path", "evil.com\r\nX: 1", "evil;id"} {
		if _, err := SanitizePublicHost(badHost); err == nil {
			t.Fatalf("expected host %q to be rejected", badHost)
		}
	}
}
