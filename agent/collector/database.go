package collector

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
	_ "modernc.org/sqlite"
)

func validateDBParams(engine, dbName string, args map[string]string) (host, port, user, dsn string, err error) {
	host = strings.TrimSpace(args["host"])
	port = strings.TrimSpace(args["port"])
	user = strings.TrimSpace(args["username"])
	dsn = strings.TrimSpace(args["dsn"])

	if err := security.ValidateDBArg(host, false); err != nil {
		return "", "", "", "", fmt.Errorf("invalid host: %w", err)
	}
	if err := security.ValidateDBArg(user, false); err != nil {
		return "", "", "", "", fmt.Errorf("invalid username: %w", err)
	}
	if err := security.ValidateDBArg(dsn, false); err != nil {
		return "", "", "", "", fmt.Errorf("invalid dsn: %w", err)
	}
	if port != "" {
		if err := security.ValidateDBArg(port, false); err != nil {
			return "", "", "", "", fmt.Errorf("invalid port: %w", err)
		}
		p, perr := strconv.Atoi(port)
		if perr != nil || p < 1 || p > 65535 {
			return "", "", "", "", fmt.Errorf("port must be between 1 and 65535")
		}
	}

	if engine == "sqlite" {
		if err := validateSQLiteDBPath(dbName); err != nil {
			return "", "", "", "", err
		}
	} else if err := security.ValidateDBArg(dbName, dsn == ""); err != nil {
		return "", "", "", "", fmt.Errorf("invalid database name: %w", err)
	}
	return host, port, user, dsn, nil
}

func validateSQLiteDBPath(dbPath string) error {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") || strings.ContainsAny(trimmed, "?#\r\n\x00|;&$`") {
		return fmt.Errorf("invalid sqlite database path")
	}
	clean := filepath.Clean(trimmed)
	for _, seg := range strings.Split(clean, string(filepath.Separator)) {
		if seg == ".." {
			return fmt.Errorf("sqlite path traversal is not permitted")
		}
	}
	lower := strings.ToLower(clean)
	if !strings.HasSuffix(lower, ".db") && !strings.HasSuffix(lower, ".sqlite") && !strings.HasSuffix(lower, ".sqlite3") {
		return fmt.Errorf("sqlite database path must end in .db, .sqlite, or .sqlite3")
	}
	for _, blocked := range []string{"/etc", "/proc", "/sys", "/dev", "/root/.ssh"} {
		if clean == blocked || strings.HasPrefix(clean, blocked+string(filepath.Separator)) {
			return fmt.Errorf("sqlite path under restricted directory is not permitted")
		}
	}
	return nil
}

func BackupDatabase(ctx context.Context, dbName string, args map[string]string) (filePath, shaHex string, sizeBytes int64, err error) {
	engine := strings.ToLower(args["engine"])
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return "", "", 0, err
	}

	backupDir := "/var/backups/nodos"
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		backupDir = filepath.Join(os.TempDir(), "nodos-backups")
		_ = os.MkdirAll(backupDir, 0o750)
	}

	ts := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(backupDir, fmt.Sprintf("%s_%s_%s.sql.gz", engine, sanitizeFilename(dbName), ts))

	cmdCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()

	var rawDump []byte
	switch engine {
	case "postgres", "postgresql":
		var cmd *exec.Cmd
		if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "pg_dump", dsn)
		} else {
			cmd = exec.CommandContext(cmdCtx, "pg_dump", "-h", host, "-p", port, "-U", user, dbName)
		}
		rawDump, err = cmd.CombinedOutput()
	case "mysql", "mariadb":
		cmd := exec.CommandContext(cmdCtx, "mysqldump", "-h", host, "-P", port, "-u", user, dbName)
		rawDump, err = cmd.CombinedOutput()
	case "sqlite":
		rawDump, err = os.ReadFile(filepath.Clean(strings.TrimSpace(dbName)))
	default:
		return "", "", 0, fmt.Errorf("backup not supported for engine: %s", engine)
	}
	if err != nil {
		return "", "", 0, fmt.Errorf("dump failed: %w (%s)", err, strings.TrimSpace(string(rawDump)))
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(rawDump); err != nil {
		return "", "", 0, err
	}
	if err := gz.Close(); err != nil {
		return "", "", 0, err
	}
	compressed := buf.Bytes()
	sum := sha256.Sum256(compressed)
	shaHex = hex.EncodeToString(sum[:])

	if err := os.WriteFile(outPath, compressed, 0o600); err != nil {
		return "", "", 0, err
	}
	return outPath, shaHex, int64(len(compressed)), nil
}

func RestoreDatabase(ctx context.Context, dbName string, args map[string]string) (string, error) {
	engine := strings.ToLower(args["engine"])
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return "", err
	}
	allowedDirs := []string{"/var/backups/nodos", filepath.Join(os.TempDir(), "nodos-backups")}
	backupPath, err := security.ValidateBackupPath(args["backup_path"], allowedDirs)
	if err != nil {
		return "", err
	}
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

	plain, err := io.ReadAll(io.LimitReader(gz, 256*1024*1024))
	if err != nil {
		return "", err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()

	switch engine {
	case "postgres", "postgresql":
		var cmd *exec.Cmd
		if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "psql", dsn, "-v", "ON_ERROR_STOP=1")
		} else {
			cmd = exec.CommandContext(cmdCtx, "psql", "-h", host, "-p", port, "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1")
		}
		cmd.Stdin = bytes.NewReader(plain)
		out, err := cmd.CombinedOutput()
		return string(out), err
	case "mysql", "mariadb":
		cmd := exec.CommandContext(cmdCtx, "mysql", "-h", host, "-P", port, "-u", user, dbName)
		cmd.Stdin = bytes.NewReader(plain)
		out, err := cmd.CombinedOutput()
		return string(out), err
	default:
		return "", fmt.Errorf("restore not supported for engine: %s", engine)
	}
}

type QueryResult struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
	Count   int      `json:"count"`
}

func QueryReadOnly(ctx context.Context, dbName string, args map[string]string) (string, error) {
	query := args["query"]
	if err := store.ValidateReadOnlySQL(query); err != nil {
		return "", err
	}
	engine := strings.ToLower(args["engine"])
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return "", err
	}

	if engine == "sqlite" {
		res, err := querySQLiteReadOnly(ctx, dbName, query)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	switch engine {
	case "postgres", "postgresql":
		wrapped := fmt.Sprintf("BEGIN READ ONLY; SET LOCAL statement_timeout = '5000ms'; %s; COMMIT;", strings.TrimSuffix(strings.TrimSpace(query), ";"))
		var cmd *exec.Cmd
		if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "psql", dsn, "--csv", "-c", wrapped)
		} else {
			cmd = exec.CommandContext(cmdCtx, "psql", "-h", host, "-p", port, "-U", user, "-d", dbName, "--csv", "-c", wrapped)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return string(out), nil
	case "mysql", "mariadb":
		cmd := exec.CommandContext(cmdCtx, "mysql", "-h", host, "-P", port, "-u", user, dbName, "-e", query)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return string(out), nil
	default:
		return "", fmt.Errorf("query runner not supported for engine: %s", engine)
	}
}

func querySQLiteReadOnly(ctx context.Context, dbPath, query string) (*QueryResult, error) {
	if err := validateSQLiteDBPath(dbPath); err != nil {
		return nil, err
	}
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cleanPath := filepath.Clean(strings.TrimSpace(dbPath))
	db, err := sql.Open("sqlite", cleanPath+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(qCtx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	res := &QueryResult{Columns: cols, Rows: make([][]any, 0)}
	for rows.Next() {
		if len(res.Rows) >= 500 {
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		res.Rows = append(res.Rows, vals)
	}
	res.Count = len(res.Rows)
	return res, rows.Err()
}

func sanitizeFilename(s string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", " ", "_", "..", "_")
	return r.Replace(s)
}
