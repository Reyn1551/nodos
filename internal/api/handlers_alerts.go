package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/store"
)

// alertRuleView hides the stored channel target and shows a masked hint instead.
type alertRuleView struct {
	store.AlertRule
	ChannelTarget      string `json:"channel_target"`
	ChannelTargetHint  string `json:"channel_target_hint,omitempty"`
	UsesDefaultChannel bool   `json:"uses_default_channel"`
	MetricDescription  string `json:"metric_description,omitempty"`
}

func (s *Server) ruleView(rule store.AlertRule) alertRuleView {
	v := alertRuleView{AlertRule: rule, MetricDescription: monitor.MetricTypes[rule.MetricType]}
	if strings.TrimSpace(rule.ChannelTarget) == "" {
		v.UsesDefaultChannel = true
		return v
	}
	plain, err := s.openSecret(rule.ChannelTarget)
	if err != nil {
		v.ChannelTargetHint = "(cannot decrypt, using default channel)"
		v.UsesDefaultChannel = true
		return v
	}
	v.ChannelTargetHint = monitor.MaskChannelTarget(rule.ChannelType, plain)
	return v
}

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAlertRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]alertRuleView, 0, len(items))
	for _, it := range items {
		out = append(out, s.ruleView(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "metric_types": monitor.MetricTypes})
}

func (s *Server) handleCreateAlertRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string  `json:"name"`
		MetricType    string  `json:"metric_type"`
		TargetID      string  `json:"target_id"`
		Threshold     float64 `json:"threshold"`
		DurationSec   int     `json:"duration_sec"`
		CooldownSec   int     `json:"cooldown_sec"`
		ChannelType   string  `json:"channel_type"`
		ChannelTarget string  `json:"channel_target"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if _, ok := monitor.MetricTypes[req.MetricType]; !ok {
		writeError(w, http.StatusBadRequest, "invalid metric_type")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Threshold < 0 || req.DurationSec < 0 || req.CooldownSec < 0 || req.DurationSec > 86400 || req.CooldownSec > 30*86400 {
		writeError(w, http.StatusBadRequest, "threshold, duration_sec and cooldown_sec must be non-negative (duration up to 1 day, cooldown up to 30 days)")
		return
	}
	req.ChannelType = strings.ToLower(strings.TrimSpace(req.ChannelType))
	target := strings.TrimSpace(req.ChannelTarget)
	sealed := ""
	if target == "" {
		// No target: the rule follows the instance default channel from Settings.
		req.ChannelType = "default"
	} else {
		if err := monitor.ValidateChannel(monitor.Channel{Type: req.ChannelType, Target: target}); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var err error
		if sealed, err = s.sealSecret(target); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt channel target")
			return
		}
	}

	rule, err := s.store.CreateAlertRule(r.Context(), store.AlertRule{
		Name:          cleanLine(req.Name),
		MetricType:    req.MetricType,
		TargetID:      cleanLine(req.TargetID),
		Threshold:     req.Threshold,
		DurationSec:   req.DurationSec,
		CooldownSec:   req.CooldownSec,
		ChannelType:   req.ChannelType,
		ChannelTarget: sealed,
		Enabled:       true,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "alert_rule.create", "alert_rule", rule.ID, rule.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"rule": s.ruleView(*rule)})
}

func (s *Server) handleToggleAlertRule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if err := s.store.UpdateAlertRuleEnabled(r.Context(), id, req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "alert_rule.toggle", "alert_rule", id, "toggled enabled state")
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": req.Enabled})
}

func (s *Server) handleDeleteAlertRule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteAlertRule(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "alert_rule.delete", "alert_rule", id, "deleted rule")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	items, err := s.store.ListIncidents(r.Context(), status)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleIncidentTrend(w http.ResponseWriter, r *http.Request) {
	days := 7
	if r.URL.Query().Get("days") == "30" {
		days = 30
	}
	trend, err := s.store.IncidentTrend(r.Context(), days, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, trend)
}

func (s *Server) handleAckIncident(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	claims := auth.UserFromContext(r.Context())
	actor := "operator"
	if claims != nil {
		actor = claims.Email
	}
	if err := s.store.AckIncident(r.Context(), id, actor); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "incident.ack", "incident", id, "acknowledged by "+actor)
	writeJSON(w, http.StatusOK, map[string]string{"status": "acknowledged"})
}

func (s *Server) handleResolveIncident(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.ResolveIncident(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "incident.resolve", "incident", id, "resolved incident")
	writeJSON(w, http.StatusOK, map[string]string{"status": "resolved"})
}

func (s *Server) handleListMaintenance(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListMaintenanceWindows(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateMaintenance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
		Minutes    int    `json:"minutes"`
	}
	if err := decodeJSON(w, r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Minutes <= 0 {
		req.Minutes = 60
	}
	if req.Minutes > 10080 {
		writeError(w, http.StatusBadRequest, "minutes cannot exceed 7 days (10080)")
		return
	}
	claims := auth.UserFromContext(r.Context())
	actor := "owner"
	if claims != nil {
		actor = claims.Email
	}
	now := time.Now().UTC()
	m, err := s.store.CreateMaintenanceWindow(r.Context(), store.MaintenanceWindow{
		Name:       cleanLine(req.Name),
		TargetType: cleanLine(req.TargetType),
		TargetID:   cleanLine(req.TargetID),
		StartsAt:   now,
		EndsAt:     now.Add(time.Duration(req.Minutes) * time.Minute),
		CreatedBy:  actor,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "maintenance.create", "maintenance", m.ID, m.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"window": m})
}

func (s *Server) handleDeleteMaintenance(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteMaintenanceWindow(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "maintenance.delete", "maintenance", id, "deleted maintenance window")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
