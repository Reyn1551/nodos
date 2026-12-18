//go:build linux

package collector

import (
	"compress/gzip"
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeSQLite(t *testing.T, path string, rows int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM items`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < rows; i++ {
		if _, err := db.Exec(`INSERT INTO items (name) VALUES (?)`, "item"); err != nil {
			t.Fatal(err)
		}
	}
}

func countRows(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSQLiteBackupVerifyAndRestore(t *testing.T) {
	root := t.TempDir()
	t.Setenv("NODOS_BACKUP_DIR", filepath.Join(root, "backups"))
	t.Setenv("NODOS_BACKUP_RCLONE_REMOTE", "")
	dbPath := filepath.Join(root, "app", "data.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	makeSQLite(t, dbPath, 25)
	ctx := context.Background()

	res, err := BackupDatabase(ctx, dbPath, map[string]string{"engine": "sqlite", "keep": "3", "trigger": "manual"})
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if !res.Verified || !strings.HasSuffix(res.FilePath, ".sqlite.gz") || res.SizeBytes == 0 || len(res.ChecksumSHA256) != 64 {
		t.Fatalf("unexpected backup result: %+v", res)
	}
	if _, err := os.Stat(res.FilePath + ".partial"); !os.IsNotExist(err) {
		t.Fatal("partial file must not remain")
	}
	if fi, _ := os.Stat(res.FilePath); fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("backup file must not be readable by others: %v", fi.Mode())
	}

	// Change the live data, then restore the snapshot.
	makeSQLite(t, dbPath, 3)
	args := map[string]string{"engine": "sqlite", "backup_path": res.FilePath, "checksum_sha256": res.ChecksumSHA256}
	if _, err := RestoreDatabase(ctx, dbPath, args); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if n := countRows(t, dbPath); n != 25 {
		t.Fatalf("restored rows = %d, want 25", n)
	}

	// A wrong checksum or a path outside the backup dir is refused.
	args["checksum_sha256"] = strings.Repeat("0", 64)
	if _, err := RestoreDatabase(ctx, dbPath, args); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	outside := filepath.Join(root, "evil.sqlite.gz")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	if _, err := RestoreDatabase(ctx, dbPath, map[string]string{"engine": "sqlite", "backup_path": outside}); err == nil {
		t.Fatal("restore from outside the backup dir must fail")
	}
}

func TestVerifyBackupFileDetectsTruncation(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		f, _ := os.Create(p)
		gz := gzip.NewWriter(f)
		_, _ = gz.Write([]byte(content))
		_ = gz.Close()
		_ = f.Close()
		return p
	}
	full := write("ok.sql.gz", "--\n-- PostgreSQL database dump\n--\nCREATE TABLE t();\n--\n-- PostgreSQL database dump complete\n--\n")
	if ok, detail, _, err := VerifyBackupFile(full, "postgres"); err != nil || !ok {
		t.Fatalf("complete pg dump should verify: %v %s", err, detail)
	}
	cut := write("cut.sql.gz", "--\n-- PostgreSQL database dump\n--\nCREATE TABLE t();\n")
	if ok, _, _, _ := VerifyBackupFile(cut, "postgres"); ok {
		t.Fatal("pg dump without the end marker must fail verification")
	}
	my := write("my.sql.gz", "-- MySQL dump 10.13\nCREATE TABLE t (id int);\n-- Dump completed on 2026-01-01\n")
	if ok, detail, _, _ := VerifyBackupFile(my, "mysql"); !ok {
		t.Fatalf("complete mysql dump should verify: %s", detail)
	}
	notSQLite := write("x.sqlite.gz", "hello")
	if ok, _, _, _ := VerifyBackupFile(notSQLite, "sqlite"); ok {
		t.Fatal("non-sqlite content must fail verification")
	}
	raw := filepath.Join(dir, "raw.sql.gz")
	_ = os.WriteFile(raw, []byte("plain text"), 0o600)
	if _, _, _, err := VerifyBackupFile(raw, "postgres"); err == nil {
		t.Fatal("a non-gzip file must return an error")
	}
}

func TestPruneBackupsKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	names := []string{"pg_shop_20260101-000000.sql.gz", "pg_shop_20260102-000000.sql.gz", "pg_shop_20260103-000000.sql.gz", "pg_other_20260101-000000.sql.gz"}
	for _, n := range names {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	pruned := pruneBackups(dir, "pg_shop_", ".sql.gz", 2)
	if len(pruned) != 1 || pruned[0] != names[0] {
		t.Fatalf("pruned = %v", pruned)
	}
	for _, n := range names[1:] {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s should remain", n)
		}
	}
}

// ---------- deploy ----------

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// setupDeployRepo creates origin with commits A and B, a checkout at B, and a fake docker on PATH.
func setupDeployRepo(t *testing.T) (composePath, checkout, commitA, commitB, bin string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("NODOS_COMPOSE_ROOTS", root)
	work := filepath.Join(root, "work")
	_ = os.MkdirAll(work, 0o755)
	gitT(t, work, "init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(work, "docker-compose.yml"), []byte("services: {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(work, "app.txt"), []byte("v1\n"), 0o644)
	gitT(t, work, "add", ".")
	gitT(t, work, "commit", "-q", "-m", "A")
	commitA = gitT(t, work, "rev-parse", "HEAD")
	_ = os.WriteFile(filepath.Join(work, "app.txt"), []byte("v2\n"), 0o644)
	gitT(t, work, "commit", "-q", "-am", "B")
	commitB = gitT(t, work, "rev-parse", "HEAD")
	origin := filepath.Join(root, "origin.git")
	gitT(t, root, "clone", "-q", "--bare", work, origin)
	checkout = filepath.Join(root, "srv", "shop")
	gitT(t, root, "clone", "-q", origin, checkout)

	bin = filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	script := "#!/bin/sh\necho \"docker $*\"\nif [ -f \"" + filepath.Join(root, "docker-fail") + "\" ]; then echo boom >&2; exit 1; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return filepath.Join(checkout, "docker-compose.yml"), checkout, commitA, commitB, root
}

func TestRunDeployCommitBranchDirtyAndDockerFailure(t *testing.T) {
	compose, checkout, commitA, commitB, root := setupDeployRepo(t)
	ctx := context.Background()

	// Roll back to A by commit.
	res, logs, err := RunDeploy(ctx, compose, map[string]string{"commit_sha": commitA[:12]})
	if err != nil {
		t.Fatalf("deploy A: %v\n%s", err, logs)
	}
	if res.PreviousCommit != commitB || res.DeployedCommit != commitA || !res.Git {
		t.Fatalf("unexpected result %+v", res)
	}
	if !strings.Contains(logs, "docker compose -f "+compose+" up -d --build") {
		t.Fatalf("compose was not run:\n%s", logs)
	}

	// Back to the branch head.
	res, logs, err = RunDeploy(ctx, compose, map[string]string{"branch": "main"})
	if err != nil || res.DeployedCommit != commitB {
		t.Fatalf("deploy main: %v %+v\n%s", err, res, logs)
	}

	// Hand edits on the server stop the deploy before anything changes.
	_ = os.WriteFile(filepath.Join(checkout, "app.txt"), []byte("hotfix\n"), 0o644)
	if _, _, err := RunDeploy(ctx, compose, map[string]string{"commit_sha": commitA}); err == nil || !strings.Contains(err.Error(), "edited directly on the server") {
		t.Fatalf("dirty checkout must refuse to deploy, got %v", err)
	}
	if head := gitT(t, checkout, "rev-parse", "HEAD"); head != commitB {
		t.Fatal("a refused deploy must not move HEAD")
	}
	gitT(t, checkout, "checkout", "--", "app.txt")

	// docker compose failing puts the checkout back on the previous commit.
	_ = os.WriteFile(filepath.Join(root, "docker-fail"), nil, 0o644)
	res, logs, err = RunDeploy(ctx, compose, map[string]string{"commit_sha": commitA})
	if err == nil {
		t.Fatal("docker failure must be reported")
	}
	if head := gitT(t, checkout, "rev-parse", "HEAD"); head != commitB || res.DeployedCommit != commitB {
		t.Fatalf("checkout should be restored to B, HEAD=%s res=%+v\n%s", head, res, logs)
	}
	_ = os.Remove(filepath.Join(root, "docker-fail"))

	// Bad input is rejected before git or docker run.
	for _, args := range []map[string]string{{"commit_sha": "--exec=x"}, {"branch": "-x"}, {"branch": "a..b"}, {"commit_sha": "zzzzzzz"}} {
		if _, _, err := RunDeploy(ctx, compose, args); err == nil {
			t.Fatalf("args %v should be rejected", args)
		}
	}
	if _, _, err := RunDeploy(ctx, compose, map[string]string{"commit_sha": strings.Repeat("d", 40)}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("unknown commit should be reported clearly, got %v", err)
	}
	if _, _, err := RunDeploy(ctx, "/etc/docker-compose.yml", nil); err == nil {
		t.Fatal("compose path outside the roots must be rejected")
	}
}

func TestRunDeployWithoutGitRefusesCommit(t *testing.T) {
	root := t.TempDir()
	t.Setenv("NODOS_COMPOSE_ROOTS", root)
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	_ = os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	app := filepath.Join(root, "plain")
	_ = os.MkdirAll(app, 0o755)
	compose := filepath.Join(app, "compose.yml")
	_ = os.WriteFile(compose, []byte("services: {}\n"), 0o644)

	if _, _, err := RunDeploy(context.Background(), compose, map[string]string{"commit_sha": "abcdef1"}); err == nil || !strings.Contains(err.Error(), "not a git checkout") {
		t.Fatalf("expected not-a-checkout error, got %v", err)
	}
	res, _, err := RunDeploy(context.Background(), compose, nil)
	if err != nil || res.Git {
		t.Fatalf("plain folder deploy should run compose only: %v %+v", err, res)
	}
}

func TestInspectProjectReportsDirtyFilesAndDeps(t *testing.T) {
	compose, checkout, _, commitB, _ := setupDeployRepo(t)
	_ = os.WriteFile(filepath.Join(checkout, "app.txt"), []byte("edited on server\n"), 0o644)
	_ = os.WriteFile(filepath.Join(checkout, "package.json"), []byte(`{"name":"x"}`), 0o644)
	res, err := InspectProject(context.Background(), compose)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Git || res.Branch != "main" || res.Head != commitB {
		t.Fatalf("unexpected git info %+v", res)
	}
	if res.DirtyFiles != 1 || len(res.DirtySample) != 1 || res.DirtySample[0] != "app.txt" {
		t.Fatalf("dirty files = %d %v", res.DirtyFiles, res.DirtySample)
	}
	if len(res.Deps) != 1 || res.Deps[0].Ecosystem != "npm" || res.Deps[0].Status != "skipped" {
		t.Fatalf("package.json without a lockfile should be skipped, got %+v", res.Deps)
	}
}
