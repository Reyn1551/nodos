package api

import (
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	nodeID := r.URL.Query().Get("node_id")
	items, err := s.store.ListContainers(r.Context(), nodeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	cid := chi.URLParam(r, "cid")
	if err := security.ValidateContainerID(cid); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	valid := map[string]bool{"start": true, "stop": true, "restart": true, "remove": true}
	if !valid[req.Action] {
		writeError(w, http.StatusBadRequest, "action must be start, stop, restart, or remove")
		return
	}

	s.audit(r, "docker."+req.Action, "container", cid, fmt.Sprintf("node=%s", nodeID))
	resp, err := s.hub.SendCommand(r.Context(), nodeID, protocol.CommandRequest{
		Action:     "docker_action",
		Target:     cid,
		Args:       map[string]string{"op": req.Action},
		TimeoutSec: 30,
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !resp.Success {
		writeError(w, http.StatusBadGateway, resp.Error)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	cid := chi.URLParam(r, "cid")
	if err := security.ValidateContainerID(cid); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tailNum, err := security.ValidateTailLines(r.URL.Query().Get("tail"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp, err := s.hub.SendCommand(r.Context(), nodeID, protocol.CommandRequest{
		Action:     "docker_logs",
		Target:     cid,
		Args:       map[string]string{"tail": fmt.Sprintf("%d", tailNum)},
		TimeoutSec: 15,
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetCompose(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	composePath := r.URL.Query().Get("path")
	if composePath == "" {
		composePath = "/srv/apps/docker-compose.yml"
	}
	cleanPath, err := security.ValidateComposePath(composePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp, err := s.hub.SendCommand(r.Context(), nodeID, protocol.CommandRequest{
		Action:     "compose_read",
		Target:     cleanPath,
		TimeoutSec: 10,
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleApplyCompose(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Apply   bool   `json:"apply"`
	}
	if err := decodeJSON(w, r, &req); err != nil || req.Path == "" || req.Content == "" {
		writeError(w, http.StatusBadRequest, "path and content are required")
		return
	}
	cleanPath, err := security.ValidateComposePath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Content) > 512*1024 {
		writeError(w, http.StatusBadRequest, "compose content exceeds 512 KB limit")
		return
	}
	applyFlag := "false"
	if req.Apply {
		applyFlag = "true"
	}
	s.audit(r, "docker.compose_update", "vps_node", nodeID, "path="+cleanPath)
	resp, err := s.hub.SendCommand(r.Context(), nodeID, protocol.CommandRequest{
		Action: "compose_apply",
		Target: cleanPath,
		Args: map[string]string{
			"content": req.Content,
			"apply":   applyFlag,
		},
		TimeoutSec: 60,
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAssignContainerProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		ProjectID string `json:"project_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	updated, err := s.store.AssignContainerProject(r.Context(), id, req.ProjectID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.store.EvaluateCompliance(r.Context())
	s.audit(r, "docker.link_project", "container", id, fmt.Sprintf("project_id=%s", updated.ProjectID))
	writeJSON(w, http.StatusOK, map[string]any{"container": updated})
}
