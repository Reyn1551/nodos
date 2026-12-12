package api

import (
	"net/http"
	"strings"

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
	if _, err := security.ValidateHTTPURL(req.URL, security.AllowPrivateTargets()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		writeError(w, http.StatusBadRequest, "method must be GET, HEAD, or POST")
		return
	}
	if req.IntervalSec == 0 {
		req.IntervalSec = 30
	}
	if req.IntervalSec < 10 || req.IntervalSec > 3600 {
		writeError(w, http.StatusBadRequest, "interval_sec must be between 10 and 3600")
		return
	}
	if req.ExpectedStatus != 0 && (req.ExpectedStatus < 100 || req.ExpectedStatus > 599) {
		writeError(w, http.StatusBadRequest, "expected_status must be between 100 and 599")
		return
	}

	ep, err := s.store.CreateAPIEndpoint(r.Context(), store.APIEndpoint{
		ProjectID:      req.ProjectID,
		Name:           cleanLine(req.Name),
		URL:            strings.TrimSpace(req.URL),
		Method:         method,
		IntervalSec:    req.IntervalSec,
		ExpectedStatus: req.ExpectedStatus,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "api_endpoint.create", "api_endpoint", ep.ID, ep.Method+" "+ep.URL)
	writeJSON(w, http.StatusCreated, map[string]any{"endpoint": ep})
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
