package collector

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/security"
)

const (
	defaultBackupDir     = "/var/backups/nodos"
	defaultBackupTimeout = 30 * time.Minute
	maxBackupTimeout     = 6 * time.Hour
)

// BackupDir is where nodos-agent writes database backups (NODOS_BACKUP_DIR, default /var/backups/nodos).
func BackupDir() string {
	if d := strings.TrimSpace(os.Getenv("NODOS_BACKUP_DIR")); d != "" && filepath.IsAbs(d) {
		return filepath.Clean(d)
	}
	return defaultBackupDir
}

// restoreDirs lists directories restores may read from, including the pre-1.1 temp fallback.
func restoreDirs() []string {
	dirs := []string{BackupDir()}
	if BackupDir() != defaultBackupDir {
		dirs = append(dirs, defaultBackupDir)
	}
	return append(dirs, filepath.Join(os.TempDir(), "nodos-backups"))
}

// BackupResult describes a finished backup file.
type BackupResult struct {
	FilePath       string   `json:"file_path"`
	ChecksumSHA256 string   `json:"checksum_sha256"`
	SizeBytes      int64    `json:"size_bytes"`
	Verified       bool     `json:"verified"`
	VerifyDetail   string   `json:"verify_detail"`
	OffsiteStatus  string   `json:"offsite_status,omitempty"`
	Pruned         []string `json:"pruned,omitempty"`
}

func timeoutFromArgs(args map[string]string, def time.Duration) time.Duration {
	if sec, err := strconv.Atoi(strings.TrimSpace(args["timeout_sec"])); err == nil && sec > 0 {
		d := time.Duration(sec) * time.Second
		if d > maxBackupTimeout {
			return maxBackupTimeout
		}
		return d
	}
	return def
}

func backupExt(engine string) string {
	switch engine {
	case "redis":
		return ".rdb.gz"
	case "sqlite":
		return ".sqlite.gz"
	default:
		return ".sql.gz"
	}
}

func backupPrefix(engine, dbName string) string {
	return fmt.Sprintf("%s_%s_", engine, sanitizeFilename(dbName))
}

// limitedBuffer keeps only the last max bytes written (enough to explain a failure).
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.buf.Write(p)
	if over := l.buf.Len() - l.max; over > 0 {
		b := l.buf.Bytes()[over:]
		kept := append([]byte(nil), b...)
		l.buf.Reset()
		l.buf.Write(kept)
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string { return strings.TrimSpace(l.buf.String()) }

// BackupDatabase streams a dump into a gzip file, verifies it, prunes old copies and optionally uploads it off-site.
// Nothing is held in memory: databases of any size work as long as the disk has room.
func BackupDatabase(ctx context.Context, dbName string, args map[string]string) (*BackupResult, error) {
	engine := strings.ToLower(args["engine"])
	if engine == "postgresql" {
		engine = "postgres"
	}
	if engine == "mariadb" {
		engine = "mysql"
	}
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return nil, err
	}
	cname, isDocker, err := parseDockerHost(host)
	if err != nil {
		return nil, err
	}

	dir := BackupDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("backup directory %s is not writable (%v); fix permissions or set NODOS_BACKUP_DIR", dir, err)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeoutFromArgs(args, defaultBackupTimeout))
	defer cancel()

	ts := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(dir, backupPrefix(engine, dbName)+ts+backupExt(engine))
	partial := outPath + ".partial"
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create backup file: %w", err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(partial)
	}

	hasher := sha256.New()
	counter := &countingWriter{}
	gzw := gzip.NewWriter(io.MultiWriter(f, hasher, counter))
	stderr := &limitedBuffer{max: 4096}

	var dumpErr error
	switch engine {
	case "postgres":
		var cmd *exec.Cmd
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "postgres"
			}
			if dbName == "" {
				dbName = user
			}
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "pg_dump", "-U", user, "--clean", "--if-exists", dbName)
		} else if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "pg_dump", "--clean", "--if-exists", dsn)
		} else {
			cmd = exec.CommandContext(cmdCtx, "pg_dump", "-h", host, "-p", port, "-U", user, "--clean", "--if-exists", dbName)
		}
		cmd.Stdout, cmd.Stderr = gzw, stderr
		dumpErr = cmd.Run()
	case "mysql":
		var cmd *exec.Cmd
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "root"
			}
			script := `exec mysqldump --single-transaction -u"$1" ${MYSQL_ROOT_PASSWORD:+-p"$MYSQL_ROOT_PASSWORD"} "$2"`
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "sh", "-c", script, "_", user, dbName)
		} else {
			cmd = exec.CommandContext(cmdCtx, "mysqldump", "--single-transaction", "-h", host, "-P", port, "-u", user, dbName)
		}
		cmd.Stdout, cmd.Stderr = gzw, stderr
		dumpErr = cmd.Run()
	case "redis":
		if !isDocker {
			cleanup()
			return nil, errors.New("redis backup requires host docker:<container>")
		}
		cmd := exec.CommandContext(cmdCtx, "docker", "exec", cname, "redis-cli", "--rdb", "-")
		cmd.Stdout, cmd.Stderr = gzw, stderr
		dumpErr = cmd.Run()
	case "sqlite":
		dumpErr = snapshotSQLite(cmdCtx, filepath.Clean(strings.TrimSpace(dbName)), dir, gzw)
	default:
		cleanup()
		return nil, fmt.Errorf("backup not supported for engine: %s", engine)
	}
	if dumpErr != nil {
		cleanup()
		if cmdCtx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("dump timed out after %s; raise the backup timeout in Settings", timeoutFromArgs(args, defaultBackupTimeout))
		}
		return nil, fmt.Errorf("dump failed: %v (%s)", dumpErr, stderr.String())
	}
	if err := gzw.Close(); err != nil {
		cleanup()
		return nil, err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partial)
		return nil, err
	}
	if err := os.Rename(partial, outPath); err != nil {
		_ = os.Remove(partial)
		return nil, err
	}

	res := &BackupResult{
		FilePath:       outPath,
		ChecksumSHA256: hex.EncodeToString(hasher.Sum(nil)),
		SizeBytes:      counter.n,
	}
	ok, detail, sum, verr := VerifyBackupFile(outPath, engine)
	res.Verified = ok && verr == nil && sum == res.ChecksumSHA256
	res.VerifyDetail = detail
	if verr != nil {
		res.VerifyDetail = verr.Error()
	} else if ok && sum != res.ChecksumSHA256 {
		res.VerifyDetail = "checksum changed after writing; the disk may be failing"
	}
	if !res.Verified {
		// An unreadable dump must never be mistaken for a good backup or count toward retention.
		_ = os.Remove(outPath)
		return res, nil
	}

	if args["trigger"] != "pre-restore" {
		keep, _ := strconv.Atoi(args["keep"])
		res.Pruned = pruneBackups(dir, backupPrefix(engine, dbName), backupExt(engine), keep)
	}
	res.OffsiteStatus = uploadOffsite(ctx, outPath)
	return res, nil
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// snapshotSQLite uses VACUUM INTO, which produces a consistent copy even while the app writes (WAL included).
func snapshotSQLite(ctx context.Context, dbPath, tmpDir string, w io.Writer) error {
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("sqlite file: %w", err)
	}
	tmp, err := os.CreateTemp(tmpDir, ".nodos-sqlite-snapshot-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath) // VACUUM INTO refuses to overwrite an existing file
	defer os.Remove(tmpPath)

	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(15000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, tmpPath); err != nil {
		return fmt.Errorf("sqlite snapshot: %w", err)
	}
	src, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(w, src)
	return err
}

// VerifyBackupFile decompresses the whole file, recomputes its SHA-256 and checks the dump has
// the start and end markers of its engine (a truncated dump fails).
func VerifyBackupFile(path, engine string) (ok bool, detail, sha string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, "", "", err
	}
	defer f.Close()
	hasher := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(f, hasher))
	if err != nil {
		return false, "", "", fmt.Errorf("not a gzip file: %w", err)
	}
	head := make([]byte, 0, 4096)
	tail := make([]byte, 0, 4096)
	buf := make([]byte, 64*1024)
	var total int64
	for {
		n, rerr := gz.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			total += int64(n)
			if len(head) < cap(head) {
				take := cap(head) - len(head)
				if take > n {
					take = n
				}
				head = append(head, chunk[:take]...)
			}
			tail = append(tail, chunk...)
			if len(tail) > 4096 {
				tail = append(tail[:0:0], tail[len(tail)-4096:]...)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return false, "", "", fmt.Errorf("corrupt gzip stream after %d bytes: %w", total, rerr)
		}
	}
	if err := gz.Close(); err != nil {
		return false, "", "", err
	}
	_, _ = io.Copy(hasher, f) // gzip trailer bytes the reader may not have consumed
	sha = hex.EncodeToString(hasher.Sum(nil))
	if total == 0 {
		return false, "dump is empty", sha, nil
	}
	h, t := string(head), string(tail)
	switch engine {
	case "postgres", "postgresql":
		if !strings.Contains(h, "PostgreSQL database dump") {
			return false, "missing pg_dump header", sha, nil
		}
		if !strings.Contains(t, "PostgreSQL database dump complete") {
			return false, "pg_dump output is truncated (no completion marker)", sha, nil
		}
	case "mysql", "mariadb":
		if !strings.Contains(h, "MySQL dump") && !strings.Contains(h, "MariaDB dump") {
			return false, "missing mysqldump header", sha, nil
		}
		if !strings.Contains(t, "Dump completed") {
			return false, "mysqldump output is truncated (no completion marker)", sha, nil
		}
	case "redis":
		if !strings.HasPrefix(h, "REDIS") {
			return false, "not a Redis RDB file", sha, nil
		}
	case "sqlite":
		if !strings.HasPrefix(h, "SQLite format 3\x00") {
			return false, "not a SQLite database file", sha, nil
		}
	}
	return true, fmt.Sprintf("ok: %d bytes uncompressed, %s markers present", total, engine), sha, nil
}

// pruneBackups keeps the newest keep files with the prefix/ext and deletes older ones.
func pruneBackups(dir, prefix, ext string, keep int) []string {
	if keep < 1 {
		keep = 7
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ext) {
			names = append(names, n)
		}
	}
	sort.Strings(names) // timestamps in the name sort chronologically
	var pruned []string
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err == nil {
			pruned = append(pruned, names[0])
		}
		names = names[1:]
	}
	return pruned
}

// uploadOffsite copies the file with rclone when NODOS_BACKUP_RCLONE_REMOTE is set (for example "b2:bucket/nodos").
func uploadOffsite(ctx context.Context, path string) string {
	remote := strings.TrimSpace(os.Getenv("NODOS_BACKUP_RCLONE_REMOTE"))
	if remote == "" {
		return ""
	}
	if strings.HasPrefix(remote, "-") || strings.ContainsAny(remote, " \t\r\n\x00") || !strings.Contains(remote, ":") {
		return "failed: NODOS_BACKUP_RCLONE_REMOTE must look like remote:bucket/path"
	}
	if _, err := exec.LookPath("rclone"); err != nil {
		return "failed: rclone is not installed on this VPS"
	}
	upCtx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	dest := strings.TrimRight(remote, "/") + "/" + filepath.Base(path)
	out, err := exec.CommandContext(upCtx, "rclone", "copyto", "--", path, dest).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return "failed: " + err.Error() + " " + msg
	}
	return "uploaded to " + remote
}

// RestoreDatabase verifies a backup (checksum + markers) and streams it into the database.
func RestoreDatabase(ctx context.Context, dbName string, args map[string]string) (string, error) {
	engine := strings.ToLower(args["engine"])
	if engine == "postgresql" {
		engine = "postgres"
	}
	if engine == "mariadb" {
		engine = "mysql"
	}
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return "", err
	}
	cname, isDocker, err := parseDockerHost(host)
	if err != nil {
		return "", err
	}
	backupPath, err := security.ValidateBackupPath(args["backup_path"], restoreDirs())
	if err != nil {
		return "", err
	}
	ok, detail, sum, verr := VerifyBackupFile(backupPath, engine)
	if verr != nil {
		return "", fmt.Errorf("backup file is unreadable: %w", verr)
	}
	if !ok {
		return "", fmt.Errorf("backup file failed verification: %s", detail)
	}
	if want := strings.ToLower(strings.TrimSpace(args["checksum_sha256"])); want != "" && want != sum {
		return "", errors.New("backup file checksum does not match the recorded one; the file was modified or damaged")
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeoutFromArgs(args, defaultBackupTimeout))
	defer cancel()

	f, err := os.Open(backupPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip backup: %w", err)
	}
	defer gz.Close()

	var cmd *exec.Cmd
	switch engine {
	case "postgres":
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "postgres"
			}
			if dbName == "" {
				dbName = user
			}
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", "-i", cname, "psql", "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1", "--single-transaction")
		} else if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "psql", dsn, "-v", "ON_ERROR_STOP=1", "--single-transaction")
		} else {
			cmd = exec.CommandContext(cmdCtx, "psql", "-h", host, "-p", port, "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1", "--single-transaction")
		}
	case "mysql":
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "root"
			}
			script := `exec mysql -u"$1" ${MYSQL_ROOT_PASSWORD:+-p"$MYSQL_ROOT_PASSWORD"} "$2"`
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", "-i", cname, "sh", "-c", script, "_", user, dbName)
		} else {
			cmd = exec.CommandContext(cmdCtx, "mysql", "-h", host, "-P", port, "-u", user, dbName)
		}
	case "sqlite":
		return restoreSQLite(filepath.Clean(strings.TrimSpace(dbName)), gz)
	default:
		return "", fmt.Errorf("restore not supported for engine: %s", engine)
	}
	out := &limitedBuffer{max: 16 * 1024}
	cmd.Stdin = gz
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			return out.String(), fmt.Errorf("restore timed out; raise the backup timeout in Settings")
		}
		return out.String(), err
	}
	return "Restore completed from " + filepath.Base(backupPath) + ".\n" + out.String(), nil
}

func restoreSQLite(target string, src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".nodos-restore-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if fi, err := os.Stat(target); err == nil {
		_ = os.Chmod(tmpPath, fi.Mode().Perm())
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	// A WAL/SHM pair from the old file would be replayed onto the restored one and corrupt it.
	_ = os.Remove(target + "-wal")
	_ = os.Remove(target + "-shm")
	return "SQLite database restored atomically. Restart the app that uses it so it reopens the file.", nil
}
