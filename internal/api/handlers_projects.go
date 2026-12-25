package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListProjects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug         string   `json:"slug"`
		Name         string   `json:"name"`
		Owner        string   `json:"owner"`
		RepoURL      string   `json:"repo_url"`
		Branch       string   `json:"branch"`
		Environment  string   `json:"environment"`
		ProjectType  string   `json:"project_type"`
		NodeIDs      []string `json:"node_ids"`
		Containers   []string `json:"containers"`
		SystemdUnits []string `json:"systemd_units"`
		ComposePath  string   `json:"compose_path"`
		AppURL       string   `json:"app_url"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	req.AppURL = cleanLine(req.AppURL)
	if req.AppURL != "" {
		if _, err := security.ValidateHTTPURL(req.AppURL, security.AllowPrivateTargets()); err != nil {
			writeError(w, http.StatusBadRequest, "invalid app_url: "+err.Error())
			return
		}
	}
	if req.ComposePath != "" {
		cleanPath, err := validateRemoteComposePath(req.ComposePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.ComposePath = cleanPath
	}

	p, rawKey, err := s.store.CreateProject(r.Context(), store.CreateProjectInput{
		Slug:         req.Slug,
		Name:         cleanLine(req.Name),
		Owner:        cleanLine(req.Owner),
		RepoURL:      cleanLine(req.RepoURL),
		Branch:       cleanLine(req.Branch),
		Environment:  cleanLine(req.Environment),
		ProjectType:  cleanLine(req.ProjectType),
		NodeIDs:      req.NodeIDs,
		Containers:   req.Containers,
		SystemdUnits: req.SystemdUnits,
		ComposePath:  req.ComposePath,
		AppURL:       req.AppURL,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.ensurePrimaryProjectEndpoint(r.Context(), p)
	if p.ProjectType != "static" {
		_, _ = s.autoLinkProjectDocker(r.Context(), p)
		_, _ = s.discoverDatabases(r.Context(), p.ID)
		if refreshed, gerr := s.store.GetProject(r.Context(), p.ID); gerr == nil {
			p = refreshed
		}
	}
	s.audit(r, "project.create", "project", p.ID, "Registered project "+p.Name)
	writeJSON(w, http.StatusCreated, map[string]any{
		"project":    p,
		"ingest_key": rawKey,
	})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	deployments, _ := s.store.ListDeployments(r.Context(), p.ID)
	metrics, _ := s.store.ListAPIMetrics(r.Context(), p.ID)
	errorsList, _ := s.store.ListErrorGroups(r.Context(), p.ID)
	allContainers, _ := s.store.ListContainers(r.Context(), "")
	linkedContainers := make([]store.ContainerRecord, 0)
	for _, c := range allContainers {
		if c.ProjectID == p.ID {
			linkedContainers = append(linkedContainers, c)
		}
	}
	allEndpoints, _ := s.store.ListAPIEndpoints(r.Context())
	projectEndpoints := make([]store.APIEndpoint, 0)
	for _, ep := range allEndpoints {
		if ep.ProjectID == p.ID {
			projectEndpoints = append(projectEndpoints, ep)
		}
	}
	allDBs, _ := s.store.ListDatabases(r.Context())
	projectDBs := make([]store.DatabaseRecord, 0)
	for _, db := range allDBs {
		if db.ProjectID == p.ID {
			projectDBs = append(projectDBs, db)
		}
	}
	trend, _ := s.store.ListAuditScores(r.Context(), p.ID, 30)
	if uptime, err := s.store.UptimeSummaries(r.Context(), time.Now()); err == nil {
		for i := range projectEndpoints {
			if u, ok := uptime[projectEndpoints[i].ID]; ok {
				projectEndpoints[i].Uptime = &u
			}
		}
	}
	var lastAudit *ProjectAuditReport
	if p.LastAuditJSON != "" {
		var rep ProjectAuditReport
		if json.Unmarshal([]byte(p.LastAuditJSON), &rep) == nil {
			lastAudit = &rep
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project":     p,
		"deployments": deployments,
		"api_metrics": metrics,
		"errors":      errorsList,
		"containers":  linkedContainers,
		"endpoints":   projectEndpoints,
		"databases":   projectDBs,
		"audit":       lastAudit,
		"audit_trend": trend,
	})
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cur, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	var req struct {
		Name        *string  `json:"name"`
		ProjectType *string  `json:"project_type"`
		AppURL      *string  `json:"app_url"`
		ComposePath *string  `json:"compose_path"`
		RepoURL     *string  `json:"repo_url"`
		NodeIDs     []string `json:"node_ids"`
		Containers  []string `json:"containers"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	name := cur.Name
	if req.Name != nil {
		name = cleanLine(*req.Name)
		if name == "" || len(name) > 120 {
			writeError(w, http.StatusBadRequest, "name must be 1 to 120 characters")
			return
		}
	}
	projectType := cur.ProjectType
	if req.ProjectType != nil {
		projectType = cleanLine(*req.ProjectType)
	}
	appURL := cur.AppURL
	if req.AppURL != nil {
		appURL = cleanLine(*req.AppURL)
		if appURL != "" {
			if _, err := security.ValidateHTTPURL(appURL, security.AllowPrivateTargets()); err != nil {
				writeError(w, http.StatusBadRequest, "invalid app_url: "+err.Error())
				return
			}
		}
	}
	composePath := cur.ComposePath
	if req.ComposePath != nil {
		composePath = strings.TrimSpace(*req.ComposePath)
		if composePath != "" {
			cleanPath, err := validateRemoteComposePath(composePath)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			composePath = cleanPath
		}
	}
	repoURL := cur.RepoURL
	if req.RepoURL != nil {
		repoURL = cleanLine(*req.RepoURL)
	}
	nodeIDs := cur.NodeIDs
	if req.NodeIDs != nil {
		nodeIDs = req.NodeIDs
	}
	containers := cur.Containers
	if req.Containers != nil {
		containers = req.Containers
	}
	updated, err := s.store.UpdateProjectSettings(r.Context(), cur.ID, name, projectType, appURL, composePath, repoURL, nodeIDs, containers)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.ensurePrimaryProjectEndpoint(r.Context(), updated)
	_ = s.store.ReconcileProjectContainerLinks(r.Context(), updated.ID, updated.Containers)
	_ = s.store.EvaluateCompliance(r.Context())
	s.audit(r, "project.update", "project", updated.ID, "Updated project configuration")
	writeJSON(w, http.StatusOK, map[string]any{"project": updated})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteProject(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "project.delete", "project", id, "Deleted project")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleSyncManifest(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var manifest protocol.NodosManifest
	if err := decodeJSON(w, r, &manifest); err != nil {
		writeError(w, http.StatusBadRequest, "invalid nodos.json manifest")
		return
	}
	for envName, entry := range manifest.Environments {
		if entry.ComposePath != "" {
			cleanPath, err := validateRemoteComposePath(entry.ComposePath)
			if err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid compose_path for %s: %s", envName, err.Error()))
				return
			}
			entry.ComposePath = cleanPath
			manifest.Environments[envName] = entry
		}
	}
	p, err := s.store.SyncProjectManifest(r.Context(), id, manifest)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "project.sync_manifest", "project", p.ID, "Synchronized nodos.json manifest")
	writeJSON(w, http.StatusOK, map[string]any{"project": p})
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	items, err := s.store.ListDeployments(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) acquireDeployLock(projectID, env string) (release func(), ok bool) {
	key := projectID + ":" + env
	s.deployMu.Lock()
	if s.activeDeploys[key] {
		s.deployMu.Unlock()
		return nil, false
	}
	s.activeDeploys[key] = true
	s.deployMu.Unlock()
	return func() {
		s.deployMu.Lock()
		delete(s.activeDeploys, key)
		s.deployMu.Unlock()
	}, true
}

func (s *Server) handleListSecrets(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	reveal := r.URL.Query().Get("reveal") == "1"
	if reveal {
		claims := auth.UserFromContext(r.Context())
		if claims == nil || (claims.Role != "owner" && claims.Role != "admin" && claims.Role != "operator") {
			writeError(w, http.StatusForbidden, "only owner/admin/operator may reveal secrets")
			return
		}
		s.audit(r, "secrets.reveal", "project", id, "Revealed encrypted environment variables")
	}
	items, err := s.store.ListSecrets(r.Context(), s.vault, id, reveal)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUpdateSecrets(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Environment string `json:"environment"`
		KeyName     string `json:"key_name"`
		Value       string `json:"value"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	keyName := strings.TrimSpace(req.KeyName)
	if !isValidEnvKey(keyName) {
		writeError(w, http.StatusBadRequest, "key_name must match ^[A-Za-z_][A-Za-z0-9_]{0,127}$")
		return
	}
	if len(req.Value) > 65536 {
		writeError(w, http.StatusBadRequest, "secret value exceeds 64 KB limit")
		return
	}
	if req.Environment == "" {
		req.Environment = "production"
	}
	claims := auth.UserFromContext(r.Context())
	actor := "owner"
	if claims != nil {
		actor = claims.Email
	}
	if err := s.store.UpsertSecret(r.Context(), s.vault, id, cleanLine(req.Environment), keyName, req.Value, actor); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "secrets.upsert", "project", id, "Updated secret "+keyName)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	keyName, err := s.store.DeleteSecret(r.Context(), id, chi.URLParam(r, "secretId"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "secret not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "secrets.delete", "project", id, "Deleted secret "+keyName)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
