package store

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/reynboo/nodos/internal/auth"
)

func TestAdminSeedNeverUsesWeakPassword(t *testing.T) {
	for _, tc := range []struct {
		name, env   string
		wantWarning bool
	}{
		{"empty generates", "", false},
		{"legacy default rejected", LegacyDefaultAdminPassword, true},
		{"short rejected", "short-pw", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NODOS_ADMIN_EMAIL", "Owner@Example.com")
			t.Setenv("NODOS_ADMIN_PASSWORD", tc.env)
			dir := t.TempDir()
			st, err := Open(filepath.Join(dir, "nodos.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if (st.SeedWarning != "") != tc.wantWarning {
				t.Fatalf("SeedWarning = %q, want warning %v", st.SeedWarning, tc.wantWarning)
			}
			if st.InitialAdminPasswordFile == "" {
				t.Fatal("generated password must be written to a file")
			}
			raw, err := os.ReadFile(st.InitialAdminPasswordFile)
			if err != nil {
				t.Fatal(err)
			}
			m := regexp.MustCompile(`password: (\S+)`).FindSubmatch(raw)
			if m == nil {
				t.Fatalf("password line missing: %s", raw)
			}
			pw := string(m[1])
			if len(pw) < MinAdminPasswordLen || pw == tc.env {
				t.Fatalf("generated password is weak: %q", pw)
			}
			u, err := st.GetUserByEmail(context.Background(), "owner@example.com")
			if err != nil {
				t.Fatalf("owner should be stored with a lowercased email: %v", err)
			}
			if !auth.VerifyPassword(pw, u.PasswordHash) {
				t.Fatal("password in the file must log in")
			}
			if tc.env != "" && auth.VerifyPassword(tc.env, u.PasswordHash) {
				t.Fatal("rejected env password must not log in")
			}
			st.RemoveInitialAdminPasswordFile()
			if _, err := os.Stat(st.InitialAdminPasswordFile); !os.IsNotExist(err) {
				t.Fatalf("password file should be removed, stat err = %v", err)
			}
		})
	}
}

func TestAdminSeedKeepsStrongEnvPassword(t *testing.T) {
	t.Setenv("NODOS_ADMIN_EMAIL", "")
	t.Setenv("NODOS_ADMIN_PASSWORD", "a-long-enough-password")
	st, err := Open(filepath.Join(t.TempDir(), "nodos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.InitialAdminPasswordFile != "" || st.SeedWarning != "" {
		t.Fatalf("strong password should be used as is (file %q, warning %q)", st.InitialAdminPasswordFile, st.SeedWarning)
	}
	u, err := st.GetUserByEmail(context.Background(), "admin@nodos.local")
	if err != nil || !auth.VerifyPassword("a-long-enough-password", u.PasswordHash) {
		t.Fatalf("env password should log in: %v", err)
	}
}

func TestSeedAlertRulesV2RunsOnceAndSettings(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "nodos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	before, _ := st.ListAlertRules(ctx)
	if err := st.SeedAlertRulesV2(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := st.ListAlertRules(ctx)
	if len(after)-len(before) != len(DefaultAlertRulesV2()) {
		t.Fatalf("expected %d new rules, got %d", len(DefaultAlertRulesV2()), len(after)-len(before))
	}
	// A user who deletes a seeded rule must not see it come back on the next start.
	if err := st.DeleteAlertRule(ctx, after[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SeedAlertRulesV2(ctx); err != nil {
		t.Fatal(err)
	}
	again, _ := st.ListAlertRules(ctx)
	if len(again) != len(after)-1 {
		t.Fatalf("seeding must run only once, rules %d -> %d", len(after), len(again))
	}

	if v := st.SettingInt(ctx, "x.int", 5); v != 5 {
		t.Fatalf("default int = %d", v)
	}
	_ = st.SetSetting(ctx, "x.int", "12")
	_ = st.SetSetting(ctx, "x.bool", "false")
	if st.SettingInt(ctx, "x.int", 5) != 12 || st.SettingBool(ctx, "x.bool", true) {
		t.Fatal("stored settings not read back")
	}
	_ = st.SetSetting(ctx, "x.int", "not-a-number")
	if st.SettingInt(ctx, "x.int", 5) != 5 {
		t.Fatal("unparsable int should fall back to the default")
	}
	_ = st.DeleteSetting(ctx, "x.bool")
	if !st.SettingBool(ctx, "x.bool", true) {
		t.Fatal("deleted setting should fall back to the default")
	}
}
