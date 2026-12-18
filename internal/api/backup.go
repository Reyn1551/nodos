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
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

var errBackupRunning = errors.New("a backup of this database is already running")

// backupAgentResult is the metadata nodos-agent returns for a backup.
type backupAgentResult struct {
	FilePath       string   `json:"file_path"`
	ChecksumSHA256 string   `json:"checksum_sha256"`
	SizeBytes      int64    `json:"size_bytes"`
	Verified       bool     `json:"verified"`
	VerifyDetail   string   `json:"verify_detail"`
	OffsiteStatus  string   `json:"offsite_status"`
	Pruned         []string `json:"pruned"`
}

func (s *Server) dbArgs(db *store.DatabaseRecord) map[string]string {
	dsn := ""
	if db.EncryptedDSN != "" {
		if plain, err := s.vault.Decrypt(db.EncryptedDSN); err == nil {
			dsn = plain
		}
	}
	return map[string]string{
		"engine":   db.Engine,
		"host":     db.Host,
		"port":     fmt.Sprintf("%d", db.Port),
		"username": db.Username,
		"dsn":      dsn,
	}
}

// runBackup asks the agent for a backup and always records the attempt, successful or not.
func (s *Server) runBackup(ctx context.Context, db *store.DatabaseRecord, trigger string) (*store.DBBackup, *protocol.CommandResponse, error) {
	s.backupMu.Lock()
	if s.activeBackups[db.ID] {
		s.backupMu.Unlock()
		return nil, nil, errBackupRunning
	}
	s.activeBackups[db.ID] = true
	s.backupMu.Unlock()
	defer func() {
		s.backupMu.Lock()
		delete(s.activeBackups, db.ID)
		s.backupMu.Unlock()
	}()

	rec := store.DBBackup{DatabaseID: db.ID, TriggerSource: trigger, StorageTarget: "agent-local"}
	if !store.BackupSupported(db.Engine) {
		rec.Status = "failed"
		rec.ErrorMsg = "backups are not supported for engine " + db.Engine
		saved, err := s.store.CreateDBBackup(ctx, rec)
		return saved, nil, err
	}

	timeoutMin := clampInt(s.store.SettingInt(ctx, setBackupTimeoutMin, defBackupTimeoutMin), 1, 360)
	args := s.dbArgs(db)
	args["keep"] = fmt.Sprintf("%d", clampInt(s.store.SettingInt(ctx, setBackupKeep, defBackupKeep), 1, 365))
	args["timeout_sec"] = fmt.Sprintf("%d", timeoutMin*60)
	args["trigger"] = trigger

	var resp *protocol.CommandResponse
	var cmdErr error
	if !s.commander.IsNodeConnected(db.NodeID) {
		cmdErr = errors.New("VPS agent is offline")
	} else {
		resp, cmdErr = s.commander.SendCommand(ctx, db.NodeID, protocol.CommandRequest{
			Action:     "db_backup",
			Target:     db.DBName,
			Args:       args,
			TimeoutSec: timeoutMin*60 + 30,
		})
	}

	switch {
	case cmdErr != nil:
		rec.Status = "failed"
		rec.ErrorMsg = cmdErr.Error()
	case !resp.Success:
		rec.Status = "failed"
		rec.ErrorMsg = strings.TrimSpace(resp.Error + " " + resp.Stderr)
	default:
		var meta backupAgentResult
		if len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &meta)
		}
		rec.Status = "completed"
		rec.FilePath = nonEmptyOr(meta.FilePath, strings.TrimSpace(resp.Stdout))
		rec.ChecksumSHA256 = meta.ChecksumSHA256
		rec.SizeBytes = meta.SizeBytes
		rec.Verified = meta.Verified
		rec.VerifyDetail = meta.VerifyDetail
		rec.OffsiteStatus = meta.OffsiteStatus
		if strings.HasPrefix(meta.OffsiteStatus, "uploaded") {
			rec.StorageTarget = "agent-local+offsite"
		}
		if !meta.Verified {
			// A dump that cannot be read back is not a backup.
			rec.Status = "failed"
			rec.ErrorMsg = "backup file failed verification: " + nonEmptyOr(meta.VerifyDetail, "no verification result")
		}
	}
	saved, err := s.store.CreateDBBackup(ctx, rec)
	if err != nil {
		return nil, resp, err
	}
	if s.hub != nil {
		s.hub.BroadcastLive("backup_finished", map[string]any{"database_id": db.ID, "status": saved.Status})
	}
	return saved, resp, nil
}

func (s *Server) handleTriggerDBBackup(w http.ResponseWriter, r *http.Request) {
	db, err := s.store.GetDatabase(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	s.audit(r, "database.backup", "database", db.ID, "Triggered backup for "+db.Name)
	bkp, resp, err := s.runBackup(r.Context(), db, "manual")
	if errors.Is(err, errBackupRunning) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := http.StatusOK
	if bkp.Status != "completed" {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{"backup": bkp, "response": resp, "error": bkp.ErrorMsg})
}

func (s *Server) handleUpdateBackupSchedule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		BackupCron string `json:"backup_cron"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	expr := strings.TrimSpace(req.BackupCron)
	if expr != "" {
		sched, err := monitor.ParseCron(expr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid backup_cron: "+err.Error())
			return
		}
		expr = sched.String()
	}
	if err := s.store.UpdateDatabaseBackupCron(r.Context(), id, expr); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.audit(r, "database.schedule", "database", id, "backup_cron="+nonEmptyOr(expr, "disabled"))
	db, _ := s.store.GetDatabase(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"database": db, "next_run": nextRun(expr)})
}

func nextRun(expr string) *time.Time {
	if expr == "" {
		return nil
	}
	sched, err := monitor.ParseCron(expr)
	if err != nil {
		return nil
	}
	t, ok := sched.Next(time.Now())
	if !ok {
		return nil
	}
	return &t
}

func (s *Server) handleRestoreDBBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db, err := s.store.GetDatabase(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	var req struct {
		BackupID           string `json:"backup_id"`
		BackupPath         string `json:"backup_path"`
		ConfirmName        string `json:"confirm_name"`
		SkipSafetySnapshot bool   `json:"skip_safety_snapshot"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if req.ConfirmName != db.DBName {
		writeError(w, http.StatusBadRequest, "confirm_name must exactly match target db_name: "+db.DBName)
		return
	}

	// Only backups Nodos recorded for this database can be restored.
	backups, err := s.store.ListDBBackups(ctx, db.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var chosen *store.DBBackup
	for i := range backups {
		b := backups[i]
		if b.Status != "completed" {
			continue
		}
		if (req.BackupID != "" && b.ID == req.BackupID) || (req.BackupID == "" && req.BackupPath != "" && b.FilePath == req.BackupPath) {
			chosen = &b
			break
		}
	}
	if chosen == nil {
		writeError(w, http.StatusBadRequest, "backup not found: choose a completed backup of this database")
		return
	}
	if !s.commander.IsNodeConnected(db.NodeID) {
		writeError(w, http.StatusServiceUnavailable, "VPS agent is offline; nothing was restored")
		return
	}

	// Safety net: snapshot the current data first so a wrong restore can be undone.
	var safety *store.DBBackup
	if !req.SkipSafetySnapshot {
		safety, _, err = s.runBackup(ctx, db, "pre-restore")
		if errors.Is(err, errBackupRunning) {
			writeError(w, http.StatusConflict, "a backup of this database is running; try again when it finishes")
			return
		}
		if err != nil || safety == nil || safety.Status != "completed" {
			msg := "safety snapshot failed"
			if safety != nil && safety.ErrorMsg != "" {
				msg += ": " + safety.ErrorMsg
			} else if err != nil {
				msg += ": " + err.Error()
			}
			writeError(w, http.StatusBadGateway, msg+". Restore was not started. Fix the backup problem first, or retry with skip_safety_snapshot if the current data is already lost.")
			return
		}
	}

	s.audit(r, "database.restore", "database", db.ID, fmt.Sprintf("Restore from backup %s (%s), safety snapshot %s", chosen.ID, chosen.FilePath, backupIDOr(safety)))
	timeoutMin := clampInt(s.store.SettingInt(ctx, setBackupTimeoutMin, defBackupTimeoutMin), 1, 360)
	args := s.dbArgs(db)
	args["backup_path"] = chosen.FilePath
	args["checksum_sha256"] = chosen.ChecksumSHA256
	args["timeout_sec"] = fmt.Sprintf("%d", timeoutMin*60)
	resp, cmdErr := s.commander.SendCommand(ctx, db.NodeID, protocol.CommandRequest{
		Action:     "db_restore",
		Target:     db.DBName,
		Args:       args,
		TimeoutSec: timeoutMin*60 + 30,
	})
	if cmdErr != nil {
		writeError(w, http.StatusServiceUnavailable, cmdErr.Error())
		return
	}
	out := map[string]any{"success": resp.Success, "stdout": resp.Stdout, "error": resp.Error, "restored_from": chosen, "safety_snapshot": safety}
	if !resp.Success {
		writeJSON(w, http.StatusBadGateway, out)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func backupIDOr(b *store.DBBackup) string {
	if b == nil {
		return "skipped"
	}
	return b.ID
}

// runScheduledBackups starts every backup whose cron schedule came due since its last scheduled attempt.
// A schedule missed while the server was down runs once at the next check.
func (s *Server) runScheduledBackups(ctx context.Context, now time.Time) {
	dbs, err := s.store.ListDatabases(ctx)
	if err != nil {
		s.log.Warn("backup scheduler: list databases", "err", err)
		return
	}
	last, err := s.store.LastScheduledBackupAt(ctx)
	if err != nil {
		s.log.Warn("backup scheduler: read history", "err", err)
		return
	}
	sem := make(chan struct{}, 2)
	for i := range dbs {
		db := dbs[i]
		expr := strings.TrimSpace(db.BackupCron)
		if expr == "" || !store.BackupSupported(db.Engine) {
			continue
		}
		sched, err := monitor.ParseCron(expr)
		if err != nil {
			s.log.Warn("backup scheduler: invalid cron, skipping", "database", db.Name, "cron", expr, "err", err)
			continue
		}
		since := db.CreatedAt
		if t, ok := last[db.ID]; ok {
			since = t
		}
		if !sched.DueSince(since.In(time.Local), now.In(time.Local)) {
			continue
		}
		full, err := s.store.GetDatabase(ctx, db.ID)
		if err != nil {
			continue
		}
		go func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			bkp, _, err := s.runBackup(ctx, full, "scheduled")
			switch {
			case errors.Is(err, errBackupRunning):
				return
			case err != nil:
				s.log.Error("scheduled backup could not be recorded", "database", full.Name, "err", err)
			case bkp.Status != "completed":
				s.log.Warn("scheduled backup failed", "database", full.Name, "err", bkp.ErrorMsg)
			default:
				s.log.Info("scheduled backup completed", "database", full.Name, "file", bkp.FilePath, "bytes", bkp.SizeBytes)
			}
		}()
	}
}
