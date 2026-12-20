package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

type DiscoverDatabasesResult struct {
	AddedCount    int                    `json:"added_count"`
	ExistingCount int                    `json:"existing_count"`
	TotalCount    int                    `json:"total_count"`
	Databases     []store.DatabaseRecord `json:"databases"`
}

func detectDatabaseFromContainer(c store.ContainerRecord) (engine string, port int, user string, dbName string, ok bool) {
	img := strings.ToLower(strings.TrimSpace(c.Image))
	cname := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Name), "/"))
	if strings.Contains(img, "exporter") || strings.Contains(cname, "exporter") {
		return "", 0, "", "", false
	}

	switch {
	case strings.Contains(img, "postgres") || strings.Contains(img, "postgis") || strings.Contains(img, "timescaledb") || strings.Contains(img, "pgvector"):
		return "postgres", 5432, "postgres", "postgres", true
	case strings.Contains(img, "mariadb"):
		return "mariadb", 3306, "root", "mysql", true
	case strings.Contains(img, "mysql"):
		return "mysql", 3306, "root", "mysql", true
	case strings.Contains(img, "redis") || strings.Contains(img, "valkey") || strings.Contains(img, "dragonfly"):
		return "redis", 6379, "", "0", true
	case strings.Contains(img, "mongo"):
		return "mongodb", 27017, "", "admin", true
	}

	// Secondary name token check for custom DB image builds
	parts := strings.FieldsFunc(cname, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	for _, p := range parts {
		switch p {
		case "postgres", "postgresql", "postgis", "timescaledb":
			return "postgres", 5432, "postgres", "postgres", true
		case "mariadb":
			return "mariadb", 3306, "root", "mysql", true
		case "mysql":
			return "mysql", 3306, "root", "mysql", true
		case "redis", "valkey":
			return "redis", 6379, "", "0", true
		case "mongo", "mongodb":
			return "mongodb", 27017, "", "admin", true
		}
	}
	return "", 0, "", "", false
}

func (s *Server) discoverDatabases(ctx context.Context, projectFilterID string) (*DiscoverDatabasesResult, error) {
	allContainers, err := s.store.ListContainers(ctx, "")
	if err != nil {
		return nil, err
	}
	existingDBs, err := s.store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}

	var targetProj *store.Project
	var targetTokens []string
	allowedNodes := map[string]bool{}
	if projectFilterID != "" {
		targetProj, err = s.store.GetProject(ctx, projectFilterID)
		if err != nil {
			return nil, err
		}
		targetTokens = projectMatchTokens(targetProj)
		for _, nid := range targetProj.NodeIDs {
			if trimmed := strings.TrimSpace(nid); trimmed != "" {
				allowedNodes[trimmed] = true
			}
		}
	}

	var allProjects []store.Project
	if projectFilterID == "" {
		allProjects, _ = s.store.ListProjects(ctx)
	}

	byNodeHost := make(map[string]store.DatabaseRecord, len(existingDBs))
	byNodeEngineName := make(map[string]bool, len(existingDBs))
	existingCount := 0
	for _, d := range existingDBs {
		if projectFilterID == "" || d.ProjectID == projectFilterID {
			existingCount++
		}
		byNodeHost[d.NodeID+"|"+strings.ToLower(strings.TrimSpace(d.Host))] = d
		byNodeEngineName[d.NodeID+"|"+strings.ToLower(d.Engine)+"|"+strings.ToLower(strings.TrimSpace(d.Name))] = true
	}

	added := 0
	for _, c := range allContainers {
		resolvedProjectID := c.ProjectID
		if projectFilterID != "" {
			if c.ProjectID == projectFilterID {
				resolvedProjectID = projectFilterID
			} else if c.ProjectID == "" && (len(allowedNodes) == 0 || allowedNodes[c.NodeID]) && containerMatchesTokens(c, targetTokens) {
				resolvedProjectID = projectFilterID
			} else {
				continue
			}
		} else if resolvedProjectID == "" {
			// Best-effort match against non-static projects when scanning globally
			for i := range allProjects {
				p := &allProjects[i]
				if p.ProjectType == "static" {
					continue
				}
				if containerMatchesTokens(c, projectMatchTokens(p)) {
					resolvedProjectID = p.ID
					break
				}
			}
		}

		engine, port, defUser, defDBName, ok := detectDatabaseFromContainer(c)
		if !ok {
			continue
		}

		cleanName := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		hostVal := "docker:" + cleanName
		nodeHostKey := c.NodeID + "|" + strings.ToLower(hostVal)
		nodeEngKey := c.NodeID + "|" + engine + "|" + strings.ToLower(cleanName)

		if prev, exists := byNodeHost[nodeHostKey]; exists {
			if prev.ProjectID == "" && resolvedProjectID != "" {
				_, _ = s.store.UpdateDatabaseProject(ctx, prev.ID, resolvedProjectID)
			}
			if prev.DBName == "postgres" || prev.DBName == "mysql" || prev.Username == "postgres" || prev.Username == "root" {
				metaDB, metaUser := s.inspectDockerMeta(ctx, c.NodeID, cleanName, engine)
				nextDB, nextUser := "", ""
				if metaDB != "" && (prev.DBName == "postgres" || prev.DBName == "mysql") && metaDB != prev.DBName {
					nextDB = metaDB
				}
				if metaUser != "" && (prev.Username == "postgres" || prev.Username == "root") && metaUser != prev.Username {
					nextUser = metaUser
				}
				if nextDB != "" || nextUser != "" {
					_, _ = s.store.UpdateDatabaseTargetMeta(ctx, prev.ID, nextDB, nextUser)
				}
			}
			continue
		}
		if byNodeEngineName[nodeEngKey] {
			continue
		}

		dbName := defDBName
		user := defUser

		if metaDB, metaUser := s.inspectDockerMeta(ctx, c.NodeID, cleanName, engine); metaDB != "" || metaUser != "" {
			if metaDB != "" {
				dbName = metaDB
			}
			if metaUser != "" {
				user = metaUser
			}
		}

		dsn := fmt.Sprintf("%s://%s@%s/%s", engine, user, hostVal, dbName)
		created, cerr := s.store.CreateDatabase(ctx, s.vault, store.DatabaseRecord{
			Name:       cleanName,
			Engine:     engine,
			NodeID:     c.NodeID,
			ProjectID:  resolvedProjectID,
			Host:       hostVal,
			Port:       port,
			DBName:     dbName,
			Username:   user,
			BackupCron: "0 2 * * *",
			MaxConns:   100,
		}, dsn)
		if cerr != nil {
			continue
		}

		byNodeHost[nodeHostKey] = *created
		byNodeEngineName[nodeEngKey] = true
		added++

		// Best-effort live health check on newly discovered DB
		_, _, _ = s.checkDatabaseHealth(ctx, created)
	}

	_ = s.store.EvaluateCompliance(ctx)

	refreshed, err := s.store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.DatabaseRecord, 0)
	for _, d := range refreshed {
		if projectFilterID == "" || d.ProjectID == projectFilterID {
			out = append(out, d)
		}
	}

	return &DiscoverDatabasesResult{
		AddedCount:    added,
		ExistingCount: existingCount,
		TotalCount:    len(out),
		Databases:     out,
	}, nil
}

func (s *Server) inspectDockerMeta(ctx context.Context, nodeID, cleanName, engine string) (string, string) {
	inspectCtx, inspectCancel := context.WithTimeout(ctx, 5*time.Second)
	defer inspectCancel()
	resp, cmdErr := s.hub.SendCommand(inspectCtx, nodeID, protocol.CommandRequest{
		Action:     "db_inspect_container",
		Target:     cleanName,
		Args:       map[string]string{"engine": engine},
		TimeoutSec: 5,
	})
	if cmdErr != nil || resp == nil || !resp.Success || len(resp.Data) == 0 {
		return "", ""
	}
	var meta struct {
		DBName   string `json:"db_name"`
		Username string `json:"username"`
	}
	if json.Unmarshal(resp.Data, &meta) != nil {
		return "", ""
	}
	return strings.TrimSpace(meta.DBName), strings.TrimSpace(meta.Username)
}

func (s *Server) checkDatabaseHealth(ctx context.Context, db *store.DatabaseRecord) (*store.DatabaseRecord, map[string]any, error) {
	dsn := ""
	if db.EncryptedDSN != "" {
		dsn, _ = s.vault.Decrypt(db.EncryptedDSN)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, cmdErr := s.hub.SendCommand(cmdCtx, db.NodeID, protocol.CommandRequest{
		Action: "db_health",
		Target: db.DBName,
		Args: map[string]string{
			"engine":   db.Engine,
			"host":     db.Host,
			"port":     fmt.Sprintf("%d", db.Port),
			"username": db.Username,
			"dsn":      dsn,
		},
		TimeoutSec: 12,
	})
	if cmdErr != nil {
		return db, nil, cmdErr
	}

	if resp != nil && resp.Success {
		var rep struct {
			Status        string  `json:"status"`
			Engine        string  `json:"engine"`
			Version       string  `json:"version"`
			LatencyMs     float64 `json:"latency_ms"`
			ActiveConns   int     `json:"active_conns"`
			MaxConns      int     `json:"max_conns"`
			SizeBytes     int64   `json:"size_bytes"`
			CacheHitRatio float64 `json:"cache_hit_ratio"`
			Detail        string  `json:"detail"`
		}
		if len(resp.Data) > 0 && json.Unmarshal(resp.Data, &rep) == nil {
			updated, uerr := s.store.UpdateDatabaseHealth(
				ctx, db.ID, rep.Status, rep.ActiveConns, rep.MaxConns, rep.SizeBytes, rep.CacheHitRatio,
			)
			if uerr == nil && updated != nil {
				db = updated
			}
			_ = s.store.EvaluateCompliance(ctx)
			return db, map[string]any{
				"status":          rep.Status,
				"engine":          rep.Engine,
				"version":         rep.Version,
				"latency_ms":      rep.LatencyMs,
				"active_conns":    rep.ActiveConns,
				"max_conns":       rep.MaxConns,
				"size_bytes":      rep.SizeBytes,
				"cache_hit_ratio": rep.CacheHitRatio,
				"detail":          nonEmptyOr(rep.Detail, resp.Stdout),
			}, nil
		}
	}

	// Graceful fallback for older nodos-agent binaries lacking db_health
	if resp != nil && strings.Contains(resp.Error, "unknown command action") && strings.HasPrefix(db.Host, "docker:") {
		cname := strings.TrimPrefix(db.Host, "docker:")
		ctrs, cerr := s.store.ListContainers(ctx, db.NodeID)
		if cerr == nil {
			for _, c := range ctrs {
				if strings.EqualFold(strings.TrimPrefix(c.Name, "/"), cname) {
					st := "down"
					detail := fmt.Sprintf("Container %s state is %s.", cname, c.State)
					if strings.EqualFold(c.State, "running") {
						st = "healthy"
						detail = fmt.Sprintf("Container %s running (upgrade nodos-agent on this VPS for deep SQL, size, and connection metrics).", cname)
					}
					if updated, uerr := s.store.UpdateDatabaseHealth(ctx, db.ID, st, db.ActiveConns, db.MaxConns, db.SizeBytes, db.CacheHitRatio); uerr == nil {
						db = updated
					}
					return db, map[string]any{
						"status":       st,
						"detail":       detail,
						"legacy_agent": true,
					}, nil
				}
			}
		}
	}

	errMsg := "database health check failed"
	if resp != nil && strings.TrimSpace(resp.Error) != "" {
		errMsg = resp.Error
	}
	return db, nil, errors.New(errMsg)
}

func (s *Server) handleDiscoverAllDatabases(w http.ResponseWriter, r *http.Request) {
	res, err := s.discoverDatabases(r.Context(), "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "database.discover", "database", "global",
		fmt.Sprintf("added=%d total=%d", res.AddedCount, res.TotalCount))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDiscoverProjectDatabases(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	res, err := s.discoverDatabases(r.Context(), id)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "project.discover_databases", "project", id,
		fmt.Sprintf("added=%d existing=%d total=%d", res.AddedCount, res.ExistingCount, res.TotalCount))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCheckDatabaseHealth(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	db, err := s.store.GetDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	updated, health, hErr := s.checkDatabaseHealth(r.Context(), db)
	if hErr != nil {
		if strings.Contains(hErr.Error(), "offline") || strings.Contains(hErr.Error(), "not connected") {
			writeError(w, http.StatusServiceUnavailable, hErr.Error())
			return
		}
		writeError(w, http.StatusBadGateway, hErr.Error())
		return
	}
	s.audit(r, "database.health_check", "database", db.ID, fmt.Sprint(health["detail"]))
	writeJSON(w, http.StatusOK, map[string]any{
		"database": updated,
		"health":   health,
	})
}

func (s *Server) handleAssignDatabaseProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		ProjectID string `json:"project_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	updated, err := s.store.UpdateDatabaseProject(r.Context(), id, req.ProjectID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.store.EvaluateCompliance(r.Context())
	s.audit(r, "database.link_project", "database", id, "project_id="+updated.ProjectID)
	writeJSON(w, http.StatusOK, map[string]any{"database": updated})
}
