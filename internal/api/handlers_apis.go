package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

func (s *Server) handleListAPIEndpoints(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAPIEndpoints(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	uptime, err := s.store.UptimeSummaries(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range items {
		if u, ok := uptime[items[i].ID]; ok {
			items[i].Uptime = &u
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateAPIEndpoint(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID      string `json:"project_id"`
		Name           string `json:"name"`
		URL            string `json:"url"`
		Method         string `json:"method"`
		IntervalSec    int    `json:"interval_sec"`
		ExpectedStatus int    `json:"expected_status"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	ep := store.APIEndpoint{
		ProjectID:      req.ProjectID,
		Name:           cleanLine(req.Name),
		URL:            strings.TrimSpace(req.URL),
		Method:         strings.ToUpper(strings.TrimSpace(req.Method)),
		IntervalSec:    req.IntervalSec,
		ExpectedStatus: req.ExpectedStatus,
	}
	if ep.Method == "" {
		ep.Method = http.MethodGet
	}
	if ep.IntervalSec == 0 {
		ep.IntervalSec = 30
	}
	if msg := validateEndpoint(ep); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	saved, err := s.store.CreateAPIEndpoint(r.Context(), ep)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "api_endpoint.create", "api_endpoint", saved.ID, saved.Method+" "+saved.URL)
	writeJSON(w, http.StatusCreated, map[string]any{"endpoint": saved})
}

// validateEndpoint returns a message for the user, or "" when the check is fine.
func validateEndpoint(ep store.APIEndpoint) string {
	if ep.Name == "" || len(ep.Name) > 120 {
		return "name must be between 1 and 120 characters"
	}
	if _, err := security.ValidateHTTPURL(ep.URL, security.AllowPrivateTargets()); err != nil {
		return err.Error()
	}
	if ep.Method != http.MethodGet && ep.Method != http.MethodHead && ep.Method != http.MethodPost {
		return "method must be GET, HEAD, or POST"
	}
	if ep.IntervalSec < 10 || ep.IntervalSec > 3600 {
		return "interval_sec must be between 10 and 3600"
	}
	if ep.ExpectedStatus != 0 && (ep.ExpectedStatus < 100 || ep.ExpectedStatus > 599) {
		return "expected_status must be between 100 and 599"
	}
	return ""
}

func (s *Server) findEndpoint(w http.ResponseWriter, r *http.Request) (store.APIEndpoint, bool) {
	id := chi.URLParam(r, "id")
	items, err := s.store.ListAPIEndpoints(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return store.APIEndpoint{}, false
	}
	for _, ep := range items {
		if ep.ID == id {
			return ep, true
		}
	}
	writeError(w, http.StatusNotFound, "uptime check not found")
	return store.APIEndpoint{}, false
}

func (s *Server) handleUpdateAPIEndpoint(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID      *string `json:"project_id"`
		Name           *string `json:"name"`
		URL            *string `json:"url"`
		Method         *string `json:"method"`
		IntervalSec    *int    `json:"interval_sec"`
		ExpectedStatus *int    `json:"expected_status"`
		Paused         *bool   `json:"paused"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	ep, ok := s.findEndpoint(w, r)
	if !ok {
		return
	}
	if req.ProjectID != nil {
		ep.ProjectID = *req.ProjectID
	}
	if req.Name != nil {
		ep.Name = cleanLine(*req.Name)
	}
	if req.URL != nil {
		ep.URL = strings.TrimSpace(*req.URL)
	}
	if req.Method != nil {
		ep.Method = strings.ToUpper(strings.TrimSpace(*req.Method))
	}
	if req.IntervalSec != nil {
		ep.IntervalSec = *req.IntervalSec
	}
	if req.ExpectedStatus != nil {
		ep.ExpectedStatus = *req.ExpectedStatus
	}
	if req.Paused != nil {
		ep.Paused = *req.Paused
	}
	if msg := validateEndpoint(ep); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.store.UpdateAPIEndpoint(r.Context(), ep); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the check")
		return
	}
	s.audit(r, "api_endpoint.update", "api_endpoint", ep.ID, fmt.Sprintf("%s %s every %ds paused=%t", ep.Method, ep.URL, ep.IntervalSec, ep.Paused))
	if saved, ok := s.findEndpoint(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"endpoint": saved})
	}
}

// handleCheckAPIEndpointNow runs one check right away, so a fix can be confirmed without waiting.
func (s *Server) handleCheckAPIEndpointNow(w http.ResponseWriter, r *http.Request) {
	ep, ok := s.findEndpoint(w, r)
	if !ok {
		return
	}
	if ep.Paused {
		writeError(w, http.StatusConflict, "this check is paused; resume it first")
		return
	}
	if err := s.checker.CheckOne(r.Context(), ep); err != nil {
		writeError(w, http.StatusInternalServerError, "could not run the check")
		return
	}
	if saved, ok := s.findEndpoint(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"endpoint": saved})
	}
}

func (s *Server) handleAPIEndpointHistory(w http.ResponseWriter, r *http.Request) {
	ep, ok := s.findEndpoint(w, r)
	if !ok {
		return
	}
	span, bucket := 24*time.Hour, time.Hour
	switch r.URL.Query().Get("range") {
	case "7d":
		span, bucket = 7*24*time.Hour, 4*time.Hour
	case "30d":
		span, bucket = 30*24*time.Hour, 24*time.Hour
	}
	buckets, err := s.store.EndpointHistory(r.Context(), ep.ID, time.Now(), span, bucket)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	outages, err := s.store.ListOutages(r.Context(), ep.ID, 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": buckets, "outages": outages})
}

func (s *Server) handleResolveErrorGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.ResolveErrorGroup(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "error group not found")
		return
	}
	s.audit(r, "error_group.resolve", "error_group", id, "Marked as fixed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteAPIEndpoint(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteAPIEndpoint(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "api_endpoint.delete", "api_endpoint", id, "Removed synthetic check")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleListAPIMetrics(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	items, err := s.store.ListAPIMetrics(r.Context(), projectID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListErrorGroups(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	items, err := s.store.ListErrorGroups(r.Context(), projectID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleTelemetryIngest(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("X-Nodos-Key"))
	if key == "" {
		if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
			key = strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		}
	}
	if key == "" {
		writeError(w, http.StatusUnauthorized, "X-Nodos-Key header is required")
		return
	}

	proj, err := s.store.AuthenticateProjectKey(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid project ingest key")
		return
	}

	var payload protocol.TelemetryIngestPayload
	if err := decodeJSONLimit(w, r, &payload, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid telemetry payload")
		return
	}
	if len(payload.RouteStats) > 200 {
		payload.RouteStats = payload.RouteStats[:200]
	}
	if len(payload.Errors) > 50 {
		payload.Errors = payload.Errors[:50]
	}

	if err := s.store.RecordTelemetryIngest(r.Context(), proj.ID, payload); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.BroadcastLive("project_telemetry", map[string]any{
		"project_id": proj.ID,
		"routes":     len(payload.RouteStats),
		"errors":     len(payload.Errors),
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted", "project_id": proj.ID})
}
