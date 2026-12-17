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
	"math"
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

type DBHealthReport struct {
	Status        string  `json:"status"`
	Engine        string  `json:"engine"`
	Version       string  `json:"version,omitempty"`
	LatencyMs     float64 `json:"latency_ms"`
	ActiveConns   int     `json:"active_conns"`
	MaxConns      int     `json:"max_conns"`
	SizeBytes     int64   `json:"size_bytes"`
	CacheHitRatio float64 `json:"cache_hit_ratio"`
	Detail        string  `json:"detail"`
}

func parseDockerHost(host string) (string, bool, error) {
	trimmed := strings.TrimSpace(host)
	if !strings.HasPrefix(trimmed, "docker:") {
		return "", false, nil
	}
	cname := strings.TrimSpace(strings.TrimPrefix(trimmed, "docker:"))
	if err := security.ValidateContainerID(cname); err != nil {
		return "", true, fmt.Errorf("invalid docker container host %q: %w", cname, err)
	}
	return cname, true, nil
}

// InspectDockerDBMeta reads non-secret database name and username env metadata from a container.
func InspectDockerDBMeta(ctx context.Context, containerName, engine string) (dbName, username string, err error) {
	cname := strings.TrimSpace(containerName)
	if err := security.ValidateContainerID(cname); err != nil {
		return "", "", fmt.Errorf("invalid container name: %w", err)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "docker", "inspect", "--format", "{{json .Config.Env}}", cname).CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("docker inspect %s failed: %w", cname, err)
	}
	var envList []string
	if err := json.Unmarshal(bytes.TrimSpace(out), &envList); err != nil {
		return "", "", err
	}
	envMap := make(map[string]string, len(envList))
	for _, entry := range envList {
		if k, v, ok := strings.Cut(entry, "="); ok {
			envMap[k] = strings.TrimSpace(v)
		}
	}

	eng := strings.ToLower(strings.TrimSpace(engine))
	switch eng {
	case "postgres", "postgresql":
		username = envMap["POSTGRES_USER"]
		if username == "" {
			username = "postgres"
		}
		dbName = envMap["POSTGRES_DB"]
		if dbName == "" {
			dbName = username
		}
	case "mysql", "mariadb":
		username = envMap["MYSQL_USER"]
		if username == "" {
			username = envMap["MARIADB_USER"]
		}
		if username == "" {
			username = "root"
		}
		dbName = envMap["MYSQL_DATABASE"]
		if dbName == "" {
			dbName = envMap["MARIADB_DATABASE"]
		}
	case "mongodb":
		username = envMap["MONGO_INITDB_ROOT_USERNAME"]
		dbName = envMap["MONGO_INITDB_DATABASE"]
		if dbName == "" {
			dbName = "admin"
		}
	case "redis":
		dbName = "0"
	}

	if err := security.ValidateDBArg(dbName, false); err != nil {
		dbName = ""
	}
	if err := security.ValidateDBArg(username, false); err != nil {
		username = ""
	}
	return dbName, username, nil
}

func (r *DBHealthReport) finalizeStatus() {
	if r.Status == "down" {
		return
	}
	if r.MaxConns > 0 && r.ActiveConns >= int(float64(r.MaxConns)*0.85) {
		r.Status = "degraded"
		return
	}
	r.Status = "healthy"
}

func parseRedisInfo(raw string, rep *DBHealthReport) {
	var hits, misses int64
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch k {
		case "redis_version":
			rep.Version = v
		case "connected_clients":
			rep.ActiveConns, _ = strconv.Atoi(v)
		case "maxclients":
			rep.MaxConns, _ = strconv.Atoi(v)
		case "used_memory":
			rep.SizeBytes, _ = strconv.ParseInt(v, 10, 64)
		case "keyspace_hits":
			hits, _ = strconv.ParseInt(v, 10, 64)
		case "keyspace_misses":
			misses, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if hits+misses > 0 {
		rep.CacheHitRatio = math.Round(10000.0*float64(hits)/float64(hits+misses)) / 100.0
	} else {
		rep.CacheHitRatio = 100.0
	}
}

func resolveDockerTarget(ctx context.Context, cname, engine, dbName, user string) (string, string) {
	metaDB, metaUser, _ := InspectDockerDBMeta(ctx, cname, engine)
	if strings.TrimSpace(dbName) == "" {
		dbName = metaDB
	}
	if strings.TrimSpace(user) == "" {
		user = metaUser
	}
	return dbName, user
}

// CheckDatabaseHealth executes a lightweight health/stat probe against a host or Docker database.
func CheckDatabaseHealth(ctx context.Context, dbName string, args map[string]string) (*DBHealthReport, error) {
	engine := strings.ToLower(strings.TrimSpace(args["engine"]))
	host, port, user, dsn, err := validateDBParams(engine, dbName, args)
	if err != nil {
		return nil, err
	}
	cname, isDocker, derr := parseDockerHost(host)
	if derr != nil {
		return nil, derr
	}

	rep := &DBHealthReport{Engine: engine, Status: "down"}
	if isDocker {
		chkCtx, chkCancel := context.WithTimeout(ctx, 5*time.Second)
		stateOut, stateErr := exec.CommandContext(chkCtx, "docker", "inspect", "--format", "{{.State.Running}}", cname).CombinedOutput()
		chkCancel()
		if stateErr != nil || strings.TrimSpace(string(stateOut)) != "true" {
			rep.Detail = fmt.Sprintf("Container %s is not running.", cname)
			return rep, nil
		}
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()

	switch engine {
	case "postgres", "postgresql":
		pgQuery := "SELECT current_setting('server_version'), (SELECT count(*) FROM pg_stat_activity), current_setting('max_connections')::int, pg_database_size(current_database()), COALESCE((SELECT round(100.0 * sum(blks_hit) / NULLIF(sum(blks_hit + blks_read), 0), 2) FROM pg_stat_database WHERE datname = current_database()), 100);"
		var cmd *exec.Cmd
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "postgres"
			}
			if dbName == "" {
				dbName = user
			}
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "psql", "-U", user, "-d", dbName, "-At", "-F", "|", "-c", pgQuery)
		} else if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "psql", dsn, "-At", "-F", "|", "-c", pgQuery)
		} else {
			cmd = exec.CommandContext(cmdCtx, "psql", "-h", host, "-p", port, "-U", user, "-d", dbName, "-At", "-F", "|", "-c", pgQuery)
		}
		out, qerr := cmd.CombinedOutput()
		rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
		if qerr != nil {
			rep.Detail = fmt.Sprintf("Postgres health check failed: %s", strings.TrimSpace(string(out)))
			return rep, nil
		}
		fields := strings.Split(strings.TrimSpace(string(out)), "|")
		if len(fields) >= 5 {
			rep.Version = fields[0]
			rep.ActiveConns, _ = strconv.Atoi(fields[1])
			rep.MaxConns, _ = strconv.Atoi(fields[2])
			rep.SizeBytes, _ = strconv.ParseInt(fields[3], 10, 64)
			rep.CacheHitRatio, _ = strconv.ParseFloat(fields[4], 64)
		}
		rep.Status = "healthy"
		rep.finalizeStatus()
		rep.Detail = fmt.Sprintf("PostgreSQL %s OK · %d/%d conns · %.1f%% cache hit · %.1fms",
			rep.Version, rep.ActiveConns, rep.MaxConns, rep.CacheHitRatio, rep.LatencyMs)
		return rep, nil

	case "mysql", "mariadb":
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "root"
			}
			sqlStr := "SELECT VERSION(), (SELECT VARIABLE_VALUE FROM performance_schema.global_status WHERE VARIABLE_NAME='Threads_connected'), @@max_connections, COALESCE((SELECT SUM(data_length + index_length) FROM information_schema.tables WHERE table_schema = DATABASE()), 0);"
			script := `exec mysql -u"$1" ${MYSQL_ROOT_PASSWORD:+-p"$MYSQL_ROOT_PASSWORD"} -D "$2" -N -B -e "$3"`
			cmd := exec.CommandContext(cmdCtx, "docker", "exec", cname, "sh", "-c", script, "_", user, dbName, sqlStr)
			out, qerr := cmd.CombinedOutput()
			rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
			if qerr != nil {
				rep.Detail = fmt.Sprintf("%s health check failed: %s", engine, strings.TrimSpace(string(out)))
				return rep, nil
			}
			fields := strings.Split(strings.TrimSpace(string(out)), "\t")
			if len(fields) >= 4 {
				rep.Version = fields[0]
				rep.ActiveConns, _ = strconv.Atoi(fields[1])
				rep.MaxConns, _ = strconv.Atoi(fields[2])
				rep.SizeBytes, _ = strconv.ParseInt(fields[3], 10, 64)
			}
			rep.CacheHitRatio = 99.0
			rep.Status = "healthy"
			rep.finalizeStatus()
			rep.Detail = fmt.Sprintf("%s %s OK · %d/%d conns · %.1fms",
				engine, rep.Version, rep.ActiveConns, rep.MaxConns, rep.LatencyMs)
			return rep, nil
		}
		out, qerr := exec.CommandContext(cmdCtx, "mysqladmin", "-h", host, "-P", port, "-u", user, "ping").CombinedOutput()
		rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
		if qerr != nil {
			rep.Detail = fmt.Sprintf("MySQL ping failed: %s", strings.TrimSpace(string(out)))
			return rep, nil
		}
		rep.Status = "healthy"
		rep.Detail = fmt.Sprintf("%s ping OK · %.1fms", engine, rep.LatencyMs)
		return rep, nil

	case "redis":
		var cmd *exec.Cmd
		if isDocker {
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "redis-cli", "INFO")
		} else {
			if port == "" {
				port = "6379"
			}
			cmd = exec.CommandContext(cmdCtx, "redis-cli", "-h", host, "-p", port, "INFO")
		}
		out, qerr := cmd.CombinedOutput()
		rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
		if qerr != nil {
			rep.Detail = fmt.Sprintf("Redis health check failed: %s", strings.TrimSpace(string(out)))
			return rep, nil
		}
		rawOut := string(out)
		if strings.Contains(rawOut, "NOAUTH") {
			rep.Status = "degraded"
			rep.Detail = fmt.Sprintf("Redis container reachable (auth required for INFO) · %.1fms", rep.LatencyMs)
			return rep, nil
		}
		parseRedisInfo(rawOut, rep)
		rep.Status = "healthy"
		rep.finalizeStatus()
		rep.Detail = fmt.Sprintf("Redis %s OK · %d clients · %.1f%% hit ratio · %.1fms",
			rep.Version, rep.ActiveConns, rep.CacheHitRatio, rep.LatencyMs)
		return rep, nil

	case "mongodb":
		if !isDocker {
			return nil, fmt.Errorf("health check requires docker:<container> for mongodb")
		}
		cmd := exec.CommandContext(cmdCtx, "docker", "exec", cname, "mongosh", "--quiet", "--eval", "db.adminCommand('ping').ok")
		out, qerr := cmd.CombinedOutput()
		if qerr != nil {
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "mongo", "--quiet", "--eval", "db.adminCommand('ping').ok")
			out, qerr = cmd.CombinedOutput()
		}
		rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
		if qerr != nil || !strings.Contains(string(out), "1") {
			rep.Detail = fmt.Sprintf("MongoDB ping failed: %s", strings.TrimSpace(string(out)))
			return rep, nil
		}
		rep.Status = "healthy"
		rep.Detail = fmt.Sprintf("MongoDB ping OK · %.1fms", rep.LatencyMs)
		return rep, nil

	case "sqlite":
		cleanPath := filepath.Clean(strings.TrimSpace(dbName))
		info, serr := os.Stat(cleanPath)
		if serr != nil {
			rep.Detail = fmt.Sprintf("SQLite file inaccessible: %v", serr)
			return rep, nil
		}
		rep.SizeBytes = info.Size()
		res, qerr := querySQLiteReadOnly(cmdCtx, cleanPath, "PRAGMA integrity_check;")
		rep.LatencyMs = math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
		if qerr != nil {
			rep.Detail = fmt.Sprintf("SQLite integrity check failed: %v", qerr)
			return rep, nil
		}
		rep.MaxConns = 1
		rep.CacheHitRatio = 100.0
		okVal := len(res.Rows) > 0 && len(res.Rows[0]) > 0 && fmt.Sprint(res.Rows[0][0]) == "ok"
		if okVal {
			rep.Status = "healthy"
			rep.Detail = fmt.Sprintf("SQLite integrity_check ok · %d bytes · %.1fms", rep.SizeBytes, rep.LatencyMs)
		} else {
			rep.Status = "degraded"
			rep.Detail = fmt.Sprintf("SQLite integrity_check returned warnings · %.1fms", rep.LatencyMs)
		}
		return rep, nil

	default:
		return nil, fmt.Errorf("health check not supported for engine: %s", engine)
	}
}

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
	} else {
		_, isDocker, derr := parseDockerHost(host)
		if derr != nil {
			return "", "", "", "", derr
		}
		required := dsn == "" && !isDocker
		if err := security.ValidateDBArg(dbName, required); err != nil {
			return "", "", "", "", fmt.Errorf("invalid database name: %w", err)
		}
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
	cname, isDocker, derr := parseDockerHost(host)
	if derr != nil {
		return "", "", 0, derr
	}

	backupDir := "/var/backups/nodos"
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		backupDir = filepath.Join(os.TempDir(), "nodos-backups")
		_ = os.MkdirAll(backupDir, 0o750)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()

	var rawDump []byte
	var stderr bytes.Buffer
	var cmd *exec.Cmd

	switch engine {
	case "postgres", "postgresql":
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
		cmd.Stderr = &stderr
		rawDump, err = cmd.Output()
	case "mysql", "mariadb":
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "root"
			}
			script := `exec mysqldump -u"$1" ${MYSQL_ROOT_PASSWORD:+-p"$MYSQL_ROOT_PASSWORD"} "$2"`
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "sh", "-c", script, "_", user, dbName)
		} else {
			cmd = exec.CommandContext(cmdCtx, "mysqldump", "-h", host, "-P", port, "-u", user, dbName)
		}
		cmd.Stderr = &stderr
		rawDump, err = cmd.Output()
	case "redis":
		if !isDocker {
			return "", "", 0, fmt.Errorf("redis backup requires docker:<container> host")
		}
		cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "redis-cli", "--rdb", "-")
		cmd.Stderr = &stderr
		rawDump, err = cmd.Output()
	case "sqlite":
		rawDump, err = os.ReadFile(filepath.Clean(strings.TrimSpace(dbName)))
	default:
		return "", "", 0, fmt.Errorf("backup not supported for engine: %s", engine)
	}
	if err != nil {
		return "", "", 0, fmt.Errorf("dump failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	ext := ".sql.gz"
	if engine == "redis" {
		ext = ".rdb.gz"
	}
	ts := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(backupDir, fmt.Sprintf("%s_%s_%s%s", engine, sanitizeFilename(dbName), ts, ext))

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
	cname, isDocker, derr := parseDockerHost(host)
	if derr != nil {
		return "", derr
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
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "postgres"
			}
			if dbName == "" {
				dbName = user
			}
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", "-i", cname, "psql", "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1")
		} else if dsn != "" {
			cmd = exec.CommandContext(cmdCtx, "psql", dsn, "-v", "ON_ERROR_STOP=1")
		} else {
			cmd = exec.CommandContext(cmdCtx, "psql", "-h", host, "-p", port, "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1")
		}
		cmd.Stdin = bytes.NewReader(plain)
		out, err := cmd.CombinedOutput()
		return string(out), err
	case "mysql", "mariadb":
		var cmd *exec.Cmd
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
		cmd.Stdin = bytes.NewReader(plain)
		out, err := cmd.CombinedOutput()
		return string(out), err
	case "sqlite":
		cleanPath := filepath.Clean(strings.TrimSpace(dbName))
		tmpFile, terr := os.CreateTemp(filepath.Dir(cleanPath), ".nodos-restore-*")
		if terr != nil {
			return "", terr
		}
		tmpPath := tmpFile.Name()
		if _, werr := tmpFile.Write(plain); werr != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			return "", werr
		}
		if cerr := tmpFile.Close(); cerr != nil {
			_ = os.Remove(tmpPath)
			return "", cerr
		}
		if rerr := os.Rename(tmpPath, cleanPath); rerr != nil {
			_ = os.Remove(tmpPath)
			return "", rerr
		}
		return "SQLite database restored atomically.", nil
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
	cname, isDocker, derr := parseDockerHost(host)
	if derr != nil {
		return "", derr
	}

	if engine == "sqlite" {
		res, err := querySQLiteReadOnly(ctx, dbName, query)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	switch engine {
	case "postgres", "postgresql":
		wrapped := fmt.Sprintf("BEGIN READ ONLY; SET LOCAL statement_timeout = '5000ms'; %s; COMMIT;", strings.TrimSuffix(strings.TrimSpace(query), ";"))
		var cmd *exec.Cmd
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "postgres"
			}
			if dbName == "" {
				dbName = user
			}
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "psql", "-U", user, "-d", dbName, "--csv", "-c", wrapped)
		} else if dsn != "" {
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
		var cmd *exec.Cmd
		if isDocker {
			dbName, user = resolveDockerTarget(cmdCtx, cname, engine, dbName, user)
			if user == "" {
				user = "root"
			}
			script := `exec mysql -u"$1" ${MYSQL_ROOT_PASSWORD:+-p"$MYSQL_ROOT_PASSWORD"} "$2" -e "$3"`
			cmd = exec.CommandContext(cmdCtx, "docker", "exec", cname, "sh", "-c", script, "_", user, dbName, query)
		} else {
			cmd = exec.CommandContext(cmdCtx, "mysql", "-h", host, "-P", port, "-u", user, dbName, "-e", query)
		}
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
