package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

func (s *Server) handleListDatabases(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListDatabases(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateDatabase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Engine     string `json:"engine"`
		NodeID     string `json:"node_id"`
		ProjectID  string `json:"project_id"`
		Host       string `json:"host"`
		Port       int    `json:"port"`
		DBName     string `json:"db_name"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		BackupCron string `json:"backup_cron"`
		MaxConns   int    `json:"max_conns"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	req.Engine = strings.ToLower(strings.TrimSpace(req.Engine))
	allowedEngines := map[string]bool{
		"postgres": true, "postgresql": true, "mysql": true, "mariadb": true,
		"redis": true, "mongodb": true, "sqlite": true,
	}
	if !allowedEngines[req.Engine] {
		writeError(w, http.StatusBadRequest, "unsupported database engine")
		return
	}
	if req.Host == "" {
		req.Host = "127.0.0.1"
	}
	if req.Port < 0 || req.Port > 65535 {
		writeError(w, http.StatusBadRequest, "port must be between 1 and 65535")
		return
	}
	if err := security.ValidateDBArg(req.Host, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := security.ValidateDBArg(req.DBName, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := security.ValidateDBArg(req.Username, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	dsn := fmt.Sprintf("%s://%s:%s@%s:%d/%s", req.Engine, req.Username, req.Password, req.Host, req.Port, req.DBName)
	db, err := s.store.CreateDatabase(r.Context(), s.vault, store.DatabaseRecord{
		Name:       cleanLine(req.Name),
		Engine:     req.Engine,
		NodeID:     req.NodeID,
		ProjectID:  req.ProjectID,
		Host:       req.Host,
		Port:       req.Port,
		DBName:     req.DBName,
		Username:   req.Username,
		BackupCron: cleanLine(req.BackupCron),
		MaxConns:   req.MaxConns,
	}, dsn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "database.create", "database", db.ID, "Registered "+db.Engine+" database "+db.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"database": db})
}

func (s *Server) handleDeleteDatabase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteDatabase(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "database.delete", "database", id, "Removed database registration")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleListDBBackups(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	items, err := s.store.ListDBBackups(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleTriggerDBBackup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	db, err := s.store.GetDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	dsn := ""
	if db.EncryptedDSN != "" {
		dsn, _ = s.vault.Decrypt(db.EncryptedDSN)
	}

	s.audit(r, "database.backup", "database", db.ID, "Triggered backup for "+db.Name)
	resp, cmdErr := s.hub.SendCommand(r.Context(), db.NodeID, protocol.CommandRequest{
		Action: "db_backup",
		Target: db.DBName,
		Args: map[string]string{
			"engine":   db.Engine,
			"host":     db.Host,
			"port":     fmt.Sprintf("%d", db.Port),
			"username": db.Username,
			"dsn":      dsn,
		},
		TimeoutSec: 60,
	})
	if cmdErr != nil {
		writeError(w, http.StatusServiceUnavailable, cmdErr.Error())
		return
	}

	status := "completed"
	errMsg := ""
	filePath := resp.Stdout
	sha256Hex := ""
	var sizeBytes int64

	if len(resp.Data) > 0 {
		var meta struct {
			FilePath       string `json:"file_path"`
			ChecksumSHA256 string `json:"checksum_sha256"`
			SizeBytes      int64  `json:"size_bytes"`
		}
		if json.Unmarshal(resp.Data, &meta) == nil {
			if meta.FilePath != "" {
				filePath = meta.FilePath
			}
			sha256Hex = meta.ChecksumSHA256
			sizeBytes = meta.SizeBytes
		}
	}
	if !resp.Success {
		status = "failed"
		errMsg = strings.TrimSpace(resp.Error + " " + resp.Stderr)
	}

	bkp, err := s.store.CreateDBBackup(r.Context(), store.DBBackup{
		DatabaseID:     db.ID,
		Status:         status,
		FilePath:       filePath,
		StorageTarget:  "local-encrypted",
		SizeBytes:      sizeBytes,
		ChecksumSHA256: sha256Hex,
		ErrorMsg:       errMsg,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backup": bkp, "response": resp})
}

func (s *Server) handleRestoreDBBackup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	db, err := s.store.GetDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	var req struct {
		BackupPath  string `json:"backup_path"`
		ConfirmName string `json:"confirm_name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if req.ConfirmName != db.DBName {
		writeError(w, http.StatusBadRequest, "confirm_name must exactly match target db_name: "+db.DBName)
		return
	}
	if strings.TrimSpace(req.BackupPath) == "" || strings.Contains(req.BackupPath, "..") || (!strings.HasSuffix(req.BackupPath, ".sql.gz") && !strings.HasSuffix(req.BackupPath, ".rdb.gz")) {
		writeError(w, http.StatusBadRequest, "invalid backup_path: must be a .sql.gz or .rdb.gz snapshot path")
		return
	}
	dsn := ""
	if db.EncryptedDSN != "" {
		dsn, _ = s.vault.Decrypt(db.EncryptedDSN)
	}

	s.audit(r, "database.restore", "database", db.ID, "Restore requested from "+req.BackupPath)
	resp, cmdErr := s.hub.SendCommand(r.Context(), db.NodeID, protocol.CommandRequest{
		Action: "db_restore",
		Target: db.DBName,
		Args: map[string]string{
			"engine":      db.Engine,
			"host":        db.Host,
			"port":        fmt.Sprintf("%d", db.Port),
			"username":    db.Username,
			"dsn":         dsn,
			"backup_path": req.BackupPath,
		},
		TimeoutSec: 90,
	})
	if cmdErr != nil {
		writeError(w, http.StatusServiceUnavailable, cmdErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDBQuery(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Query string `json:"query"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if err := store.ValidateReadOnlySQL(req.Query); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	db, err := s.store.GetDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	dsn := ""
	if db.EncryptedDSN != "" {
		dsn, _ = s.vault.Decrypt(db.EncryptedDSN)
	}

	s.audit(r, "database.query", "database", db.ID, req.Query)
	resp, cmdErr := s.hub.SendCommand(r.Context(), db.NodeID, protocol.CommandRequest{
		Action: "db_query",
		Target: db.DBName,
		Args: map[string]string{
			"engine":   db.Engine,
			"host":     db.Host,
			"port":     fmt.Sprintf("%d", db.Port),
			"username": db.Username,
			"dsn":      dsn,
			"query":    req.Query,
		},
		TimeoutSec: 8,
	})
	if cmdErr != nil {
		writeError(w, http.StatusServiceUnavailable, cmdErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
