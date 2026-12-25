package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/store"
)

type AutoLinkDockerResult struct {
	LinkedCount   int                     `json:"linked_count"`
	ExistingCount int                     `json:"existing_count"`
	TotalCount    int                     `json:"total_count"`
	MatchedNodes  []string                `json:"matched_nodes"`
	Containers    []store.ContainerRecord `json:"containers"`
}

var dockerMatchStopwords = map[string]bool{
	"app":        true,
	"web":        true,
	"api":        true,
	"www":        true,
	"com":        true,
	"org":        true,
	"net":        true,
	"dev":        true,
	"prod":       true,
	"main":       true,
	"opt":        true,
	"srv":        true,
	"var":        true,
	"home":       true,
	"docker":     true,
	"compose":    true,
	"server":     true,
	"client":     true,
	"service":    true,
	"project":    true,
	"site":       true,
	"staging":    true,
	"test":       true,
	"production": true,
	"localhost":  true,
}

func addMatchToken(seen map[string]bool, out *[]string, raw string) {
	tok := strings.ToLower(strings.TrimSpace(raw))
	if len(tok) < 3 || dockerMatchStopwords[tok] || seen[tok] {
		return
	}
	seen[tok] = true
	*out = append(*out, tok)
}

func slugifyProjectName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func compactAlphaNum(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func projectMatchTokens(p *store.Project) []string {
	seen := make(map[string]bool)
	tokens := make([]string, 0, 8)

	// 1. Slug and compact alphanumeric form
	if p.Slug != "" {
		addMatchToken(seen, &tokens, p.Slug)
		addMatchToken(seen, &tokens, compactAlphaNum(p.Slug))
	}

	// 2. Slugified project name
	if nameSlug := slugifyProjectName(p.Name); nameSlug != "" {
		addMatchToken(seen, &tokens, nameSlug)
		addMatchToken(seen, &tokens, compactAlphaNum(nameSlug))
	}

	// 3. Repository stem from RepoURL
	if rawRepo := strings.TrimSpace(p.RepoURL); rawRepo != "" {
		cleaned := strings.TrimRight(rawRepo, "/")
		cleaned = strings.TrimSuffix(cleaned, ".git")
		if idx := strings.LastIndexAny(cleaned, "/:"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		addMatchToken(seen, &tokens, cleaned)
		addMatchToken(seen, &tokens, compactAlphaNum(cleaned))
	}

	// 4. Parent directory from ComposePath (e.g. /opt/nodos/docker-compose.yml -> nodos)
	if rawCompose := strings.TrimSpace(p.ComposePath); rawCompose != "" {
		dir := filepath.Base(filepath.Dir(rawCompose))
		if dir != "." && dir != "/" {
			addMatchToken(seen, &tokens, dir)
		}
	}

	// 5. Primary hostname label from AppURL (skip www and IPs)
	if rawApp := strings.TrimSpace(p.AppURL); rawApp != "" {
		if u, err := url.Parse(rawApp); err == nil && u.Hostname() != "" {
			host := strings.ToLower(u.Hostname())
			if net.ParseIP(host) == nil {
				parts := strings.Split(host, ".")
				idx := 0
				if len(parts) > 1 && parts[0] == "www" {
					idx = 1
				}
				if idx < len(parts) {
					addMatchToken(seen, &tokens, parts[idx])
				}
			}
		}
	}

	return tokens
}

func extractImageStem(image string) string {
	s := strings.ToLower(strings.TrimSpace(image))
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	if idx := strings.Index(s, "@"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.Index(s, ":"); idx >= 0 {
		s = s[:idx]
	}
	return s
}

func valueMatchesToken(val string, tokens []string) bool {
	if val == "" {
		return false
	}
	parts := strings.FieldsFunc(val, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	for _, tok := range tokens {
		if val == tok || strings.HasPrefix(val, tok+"-") || strings.HasPrefix(val, tok+"_") {
			return true
		}
		for _, part := range parts {
			if part == tok {
				return true
			}
		}
	}
	return false
}

func containerMatchesTokens(c store.ContainerRecord, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	cleanName := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Name), "/"))
	if valueMatchesToken(cleanName, tokens) {
		return true
	}
	imageStem := extractImageStem(c.Image)
	return valueMatchesToken(imageStem, tokens)
}

func (s *Server) autoLinkProjectDocker(ctx context.Context, p *store.Project) (*AutoLinkDockerResult, error) {
	allContainers, err := s.store.ListContainers(ctx, "")
	if err != nil {
		return nil, err
	}

	tokens := projectMatchTokens(p)
	allowedNodes := make(map[string]bool, len(p.NodeIDs))
	for _, nid := range p.NodeIDs {
		if trimmed := strings.TrimSpace(nid); trimmed != "" {
			allowedNodes[trimmed] = true
		}
	}

	existingNames := make(map[string]bool, len(p.Containers))
	mergedContainers := make([]string, 0, len(p.Containers)+4)
	for _, raw := range p.Containers {
		clean := strings.TrimPrefix(strings.TrimSpace(raw), "/")
		if clean == "" {
			continue
		}
		norm := strings.ToLower(clean)
		if !existingNames[norm] {
			existingNames[norm] = true
			mergedContainers = append(mergedContainers, clean)
		}
	}

	alreadyLinkedIDs := make(map[string]bool)
	alreadyLinkedCount := 0
	for _, c := range allContainers {
		if c.ProjectID == p.ID {
			alreadyLinkedIDs[c.ID] = true
			alreadyLinkedCount++
			clean := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
			norm := strings.ToLower(clean)
			if clean != "" && !existingNames[norm] {
				existingNames[norm] = true
				mergedContainers = append(mergedContainers, clean)
			}
		}
	}

	newlyLinkedNames := 0
	matchedNodeSet := make(map[string]bool)
	needsReconcile := false

	for _, c := range allContainers {
		// Never steal a container already assigned to another project.
		if c.ProjectID != "" && c.ProjectID != p.ID {
			continue
		}
		// Respect configured VPS node scope when specified.
		if len(allowedNodes) > 0 && !allowedNodes[c.NodeID] {
			continue
		}

		cleanName := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		norm := strings.ToLower(cleanName)
		inExisting := existingNames[norm]
		matched := inExisting || containerMatchesTokens(c, tokens)
		if !matched {
			continue
		}

		if c.NodeID != "" {
			matchedNodeSet[c.NodeID] = true
		}
		if c.ProjectID == "" {
			needsReconcile = true
		}
		if !inExisting && cleanName != "" {
			existingNames[norm] = true
			mergedContainers = append(mergedContainers, cleanName)
			newlyLinkedNames++
		}
	}

	updatedNodeIDs := append([]string(nil), p.NodeIDs...)
	nodesAdded := false
	if len(updatedNodeIDs) == 0 && len(matchedNodeSet) > 0 {
		for nid := range matchedNodeSet {
			updatedNodeIDs = append(updatedNodeIDs, nid)
		}
		sort.Strings(updatedNodeIDs)
		nodesAdded = true
	}

	if newlyLinkedNames > 0 || nodesAdded || needsReconcile {
		if _, err := s.store.UpdateProjectSettings(
			ctx, p.ID, p.Name, p.ProjectType, p.AppURL, p.ComposePath, p.RepoURL, updatedNodeIDs, mergedContainers,
		); err != nil {
			return nil, err
		}
		if err := s.store.ReconcileProjectContainerLinks(ctx, p.ID, mergedContainers); err != nil {
			return nil, err
		}
		_ = s.store.EvaluateCompliance(ctx)
	}

	refreshed, err := s.store.ListContainers(ctx, "")
	if err != nil {
		return nil, err
	}
	linkedContainers := make([]store.ContainerRecord, 0)
	finalNodes := make(map[string]bool)
	matchedNodes := make([]string, 0)
	for _, c := range refreshed {
		if c.ProjectID != p.ID {
			continue
		}
		linkedContainers = append(linkedContainers, c)
		if c.NodeID != "" && !finalNodes[c.NodeID] {
			finalNodes[c.NodeID] = true
			matchedNodes = append(matchedNodes, c.NodeID)
		}
	}
	sort.Strings(matchedNodes)

	newDelta := len(linkedContainers) - alreadyLinkedCount
	if newDelta < 0 {
		newDelta = 0
	}

	return &AutoLinkDockerResult{
		LinkedCount:   newDelta,
		ExistingCount: alreadyLinkedCount,
		TotalCount:    len(linkedContainers),
		MatchedNodes:  matchedNodes,
		Containers:    linkedContainers,
	}, nil
}

func (s *Server) handleAutoLinkProjectDocker(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	res, err := s.autoLinkProjectDocker(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "project.auto_link_docker", "project", p.ID,
		fmt.Sprintf("linked=%d existing=%d total=%d", res.LinkedCount, res.ExistingCount, res.TotalCount))
	writeJSON(w, http.StatusOK, res)
}
