package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/monitor"
)

// Setting keys and their defaults. Every default is chosen so a fresh install maintains itself.
const (
	setNotifyType       = "notify.channel_type"
	setNotifyTarget     = "notify.channel_target" // sealed with the vault
	setDigestEnabled    = "digest.enabled"
	setDigestHour       = "digest.hour"
	setDigestLastSent   = "digest.last_sent"
	setAuditInterval    = "audit.interval_hours"
	setAutoRollback     = "deploy.auto_rollback"
	setHealthTimeoutSec = "deploy.health_timeout_sec"
	setBackupKeep       = "backup.keep"
	setBackupTimeoutMin = "backup.timeout_min"
	setNotifyNewLogin   = "security.notify_new_login"
	setSessionHours     = "security.session_hours"
	setAuditLogDays     = "security.audit_log_days"

	defDigestEnabled    = true
	defDigestHour       = 8
	defAuditInterval    = 24
	defAutoRollback     = true
	defHealthTimeoutSec = 90
	defBackupKeep       = 7
	defBackupTimeoutMin = 30
	defNotifyNewLogin   = true
	defSessionHours     = 24
	defAuditLogDays     = 365

	sealedPrefix = "enc:v1:"
)

// sealSecret encrypts a value for storage; empty stays empty.
func (s *Server) sealSecret(plain string) (string, error) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", nil
	}
	enc, err := s.vault.Encrypt(plain)
	if err != nil {
		return "", err
	}
	return sealedPrefix + enc, nil
}

// openSecret decrypts a sealed value; values without the prefix are legacy plaintext.
func (s *Server) openSecret(stored string) (string, error) {
	stored = strings.TrimSpace(stored)
	if !strings.HasPrefix(stored, sealedPrefix) {
		return stored, nil
	}
	return s.vault.Decrypt(strings.TrimPrefix(stored, sealedPrefix))
}

// defaultChannel resolves the instance notification channel: Settings first, then NODOS_NOTIFY_* env.
func (s *Server) defaultChannel(ctx context.Context) (monitor.Channel, bool) {
	ch, _, ok := s.defaultChannelWithSource(ctx)
	return ch, ok
}

func (s *Server) defaultChannelWithSource(ctx context.Context) (monitor.Channel, string, bool) {
	typ := s.store.SettingString(ctx, setNotifyType, "")
	sealed := s.store.SettingString(ctx, setNotifyTarget, "")
	if typ != "" && sealed != "" {
		plain, err := s.openSecret(sealed)
		if err == nil && plain != "" {
			return monitor.Channel{Type: typ, Target: plain}, "settings", true
		}
		s.log.Warn("stored notification channel cannot be decrypted", "err", err)
	}
	if ch, ok := monitor.ChannelFromEnv(); ok {
		return ch, "env", true
	}
	return monitor.Channel{}, "none", false
}

type settingsView struct {
	Notify struct {
		Configured bool   `json:"configured"`
		Source     string `json:"source"` // settings | env | none
		Type       string `json:"channel_type"`
		Hint       string `json:"channel_target_hint,omitempty"`
	} `json:"notify"`
	DigestEnabled       bool       `json:"digest_enabled"`
	DigestHour          int        `json:"digest_hour"`
	DigestLastSent      *time.Time `json:"digest_last_sent,omitempty"`
	AuditIntervalHours  int        `json:"audit_interval_hours"`
	DeployAutoRollback  bool       `json:"deploy_auto_rollback"`
	DeployHealthTimeout int        `json:"deploy_health_timeout_sec"`
	BackupKeep          int        `json:"backup_keep"`
	BackupTimeoutMin    int        `json:"backup_timeout_min"`
	NotifyNewLogin      bool       `json:"notify_new_login"`
	SessionHours        int        `json:"session_hours"`
	AuditLogDays        int        `json:"audit_log_days"`
	ServerTimezone      string     `json:"server_timezone"`
	ServerTime          time.Time  `json:"server_time"`
}

func (s *Server) buildSettingsView(ctx context.Context) settingsView {
	var v settingsView
	ch, src, ok := s.defaultChannelWithSource(ctx)
	v.Notify.Configured = ok
	v.Notify.Source = src
	if ok {
		v.Notify.Type = ch.Type
		v.Notify.Hint = monitor.MaskChannelTarget(ch.Type, ch.Target)
	}
	v.DigestEnabled = s.store.SettingBool(ctx, setDigestEnabled, defDigestEnabled)
	v.DigestHour = clampInt(s.store.SettingInt(ctx, setDigestHour, defDigestHour), 0, 23)
	if raw := s.store.SettingString(ctx, setDigestLastSent, ""); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			v.DigestLastSent = &t
		}
	}
	v.AuditIntervalHours = clampInt(s.store.SettingInt(ctx, setAuditInterval, defAuditInterval), 0, 720)
	v.DeployAutoRollback = s.store.SettingBool(ctx, setAutoRollback, defAutoRollback)
	v.DeployHealthTimeout = clampInt(s.store.SettingInt(ctx, setHealthTimeoutSec, defHealthTimeoutSec), 0, 600)
	v.BackupKeep = clampInt(s.store.SettingInt(ctx, setBackupKeep, defBackupKeep), 1, 365)
	v.BackupTimeoutMin = clampInt(s.store.SettingInt(ctx, setBackupTimeoutMin, defBackupTimeoutMin), 1, 360)
	v.NotifyNewLogin = s.store.SettingBool(ctx, setNotifyNewLogin, defNotifyNewLogin)
	v.SessionHours = s.sessionHours(ctx)
	v.AuditLogDays = s.auditLogDays(ctx)
	now := time.Now()
	v.ServerTimezone = now.Location().String()
	if name, _ := now.Zone(); v.ServerTimezone == "Local" {
		v.ServerTimezone = name
	}
	v.ServerTime = now
	return v
}

func (s *Server) sessionHours(ctx context.Context) int {
	return clampInt(s.store.SettingInt(ctx, setSessionHours, defSessionHours), 1, 720)
}

func (s *Server) auditLogDays(ctx context.Context) int {
	return clampInt(s.store.SettingInt(ctx, setAuditLogDays, defAuditLogDays), 0, 3650)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildSettingsView(r.Context()))
}

type settingsUpdate struct {
	Notify *struct {
		Type   string `json:"channel_type"`
		Target string `json:"channel_target"`
		Clear  bool   `json:"clear"`
	} `json:"notify"`
	DigestEnabled       *bool `json:"digest_enabled"`
	DigestHour          *int  `json:"digest_hour"`
	AuditIntervalHours  *int  `json:"audit_interval_hours"`
	DeployAutoRollback  *bool `json:"deploy_auto_rollback"`
	DeployHealthTimeout *int  `json:"deploy_health_timeout_sec"`
	BackupKeep          *int  `json:"backup_keep"`
	BackupTimeoutMin    *int  `json:"backup_timeout_min"`
	NotifyNewLogin      *bool `json:"notify_new_login"`
	SessionHours        *int  `json:"session_hours"`
	AuditLogDays        *int  `json:"audit_log_days"`
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsUpdate
	if err := decodeJSONLimit(w, r, &req, 32*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid settings payload")
		return
	}
	ctx := r.Context()
	changed := []string{}

	// Validate everything before writing anything, so a bad field never leaves a half-applied update.
	for _, c := range []struct {
		v        *int
		min, max int
		label    string
	}{
		{req.DigestHour, 0, 23, "digest_hour"},
		{req.AuditIntervalHours, 0, 720, "audit_interval_hours"},
		{req.DeployHealthTimeout, 0, 600, "deploy_health_timeout_sec"},
		{req.BackupKeep, 1, 365, "backup_keep"},
		{req.BackupTimeoutMin, 1, 360, "backup_timeout_min"},
		{req.SessionHours, 1, 720, "session_hours"},
		{req.AuditLogDays, 0, 3650, "audit_log_days"},
	} {
		if c.v != nil && (*c.v < c.min || *c.v > c.max) {
			writeError(w, http.StatusBadRequest, c.label+" must be between "+strconv.Itoa(c.min)+" and "+strconv.Itoa(c.max))
			return
		}
	}
	var notifyCh monitor.Channel
	if req.Notify != nil && !req.Notify.Clear {
		notifyCh = monitor.Channel{Type: strings.ToLower(strings.TrimSpace(req.Notify.Type)), Target: strings.TrimSpace(req.Notify.Target)}
		if err := monitor.ValidateChannel(notifyCh); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if req.Notify != nil {
		switch {
		case req.Notify.Clear:
			_ = s.store.DeleteSetting(ctx, setNotifyType)
			_ = s.store.DeleteSetting(ctx, setNotifyTarget)
			changed = append(changed, "notify cleared")
		default:
			ch := notifyCh
			sealed, err := s.sealSecret(ch.Target)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to encrypt channel target")
				return
			}
			if err := s.store.SetSetting(ctx, setNotifyType, ch.Type); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if err := s.store.SetSetting(ctx, setNotifyTarget, sealed); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			changed = append(changed, "notify="+ch.Type)
		}
	}

	setInt := func(key string, v *int) error {
		if v == nil {
			return nil
		}
		changed = append(changed, key+"="+strconv.Itoa(*v))
		return s.store.SetSetting(ctx, key, strconv.Itoa(*v))
	}
	setBool := func(key string, v *bool) error {
		if v == nil {
			return nil
		}
		changed = append(changed, key+"="+strconv.FormatBool(*v))
		return s.store.SetSetting(ctx, key, strconv.FormatBool(*v))
	}
	for _, err := range []error{
		setBool(setDigestEnabled, req.DigestEnabled),
		setInt(setDigestHour, req.DigestHour),
		setInt(setAuditInterval, req.AuditIntervalHours),
		setBool(setAutoRollback, req.DeployAutoRollback),
		setInt(setHealthTimeoutSec, req.DeployHealthTimeout),
		setInt(setBackupKeep, req.BackupKeep),
		setInt(setBackupTimeoutMin, req.BackupTimeoutMin),
		setBool(setNotifyNewLogin, req.NotifyNewLogin),
		setInt(setSessionHours, req.SessionHours),
		setInt(setAuditLogDays, req.AuditLogDays),
	} {
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.audit(r, "settings.update", "settings", "instance", strings.Join(changed, ", "))
	writeJSON(w, http.StatusOK, s.buildSettingsView(ctx))
}

// handleNotifyTest sends one message right away to the given channel, or to the default channel.
func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type   string `json:"channel_type"`
		Target string `json:"channel_target"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
			writeError(w, http.StatusBadRequest, "invalid payload")
			return
		}
	}
	ch := monitor.Channel{Type: strings.ToLower(strings.TrimSpace(req.Type)), Target: strings.TrimSpace(req.Target)}
	if ch.Target == "" {
		def, ok := s.defaultChannel(r.Context())
		if !ok {
			writeError(w, http.StatusBadRequest, "no notification channel configured yet")
			return
		}
		ch = def
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	err := s.notifier.SendNow(ctx, ch, monitor.Message{
		Severity: "info",
		Title:    "Test notification",
		Body:     "Nodos can reach this channel. Alerts, failed backups, failed deploys and the daily digest will arrive here.",
	})
	s.audit(r, "settings.notify_test", "settings", ch.Type, "result="+errString(err))
	if err != nil {
		writeError(w, http.StatusBadGateway, "test failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel_type": ch.Type})
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func errString(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}
