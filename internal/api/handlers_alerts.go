package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAlertRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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
	validMetrics := map[string]bool{
		"node_offline": true, "cpu_pct": true, "disk_pct": true, "endpoint_down": true,
	}
	if !validMetrics[req.MetricType] {
		writeError(w, http.StatusBadRequest, "invalid metric_type")
		return
	}
	req.ChannelType = strings.ToLower(strings.TrimSpace(req.ChannelType))
	if req.ChannelType == "" {
		req.ChannelType = "webhook"
	}
	if req.ChannelType != "webhook" && req.ChannelType != "discord" && req.ChannelType != "telegram" {
		writeError(w, http.StatusBadRequest, "channel_type must be webhook, discord, or telegram")
		return
	}
	target := strings.TrimSpace(req.ChannelTarget)
	if target != "" {
		if req.ChannelType == "telegram" && strings.Contains(target, "|") {
			if strings.ContainsAny(target, " \t\r\n") {
				writeError(w, http.StatusBadRequest, "invalid telegram token|chatID target")
				return
			}
		} else {
			if _, err := security.ValidateHTTPURL(target, security.AllowPrivateTargets()); err != nil {
				writeError(w, http.StatusBadRequest, "invalid channel_target URL: "+err.Error())
				return
			}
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
		ChannelTarget: target,
		Enabled:       true,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "alert_rule.create", "alert_rule", rule.ID, rule.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"rule": rule})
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
