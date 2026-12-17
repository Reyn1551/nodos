package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

type DiscoverAPIsResult struct {
	AddedCount    int                 `json:"added_count"`
	ExistingCount int                 `json:"existing_count"`
	TotalCount    int                 `json:"total_count"`
	Sources       []string            `json:"sources"`
	Endpoints     []store.APIEndpoint `json:"endpoints"`
}

type discoverCandidate struct {
	Name   string
	URL    string
	Method string
	Source string
}

var reSitemapLoc = regexp.MustCompile(`(?is)<loc>\s*([^<\s]+)\s*</loc>`)

func normalizeEndpointKey(method, rawURL string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		m = "GET"
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return m + " " + strings.TrimRight(strings.TrimSpace(rawURL), "/")
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		p = "/"
	}
	q := u.RawQuery
	if q != "" {
		p += "?" + q
	}
	return m + " " + strings.ToLower(u.Scheme+"://"+u.Host) + p
}

func isHTMLBody(body string) bool {
	low := strings.ToLower(body)
	return strings.Contains(low, "<!doctype") || strings.Contains(low, "<html") || strings.Contains(low, "<head") || strings.Contains(low, "<body")
}

func (s *Server) ensurePrimaryProjectEndpoint(ctx context.Context, p *store.Project) error {
	base := strings.TrimSpace(p.AppURL)
	if base == "" {
		return nil
	}
	allowPrivate := security.AllowPrivateTargets()
	if _, err := security.ValidateHTTPURL(base, allowPrivate); err != nil {
		return err
	}
	existing, err := s.store.ListAPIEndpoints(ctx)
	if err != nil {
		return err
	}
	wantKey := normalizeEndpointKey("GET", base)
	for _, ep := range existing {
		if ep.ProjectID == p.ID && normalizeEndpointKey(ep.Method, ep.URL) == wantKey {
			return nil
		}
	}
	_, err = s.store.CreateAPIEndpoint(ctx, store.APIEndpoint{
		ProjectID:      p.ID,
		Name:           p.Name + " · Home",
		URL:            strings.TrimRight(base, "/"),
		Method:         "GET",
		IntervalSec:    60,
		ExpectedStatus: 200,
	})
	return err
}

func (s *Server) handleDiscoverProjectAPIs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	p, err := s.store.GetProject(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}

	res, err := s.discoverProjectAPIs(ctx, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "project.discover_apis", "project", p.ID, fmt.Sprintf("Auto-discovered APIs: added=%d total=%d sources=%v", res.AddedCount, res.TotalCount, res.Sources))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) discoverProjectAPIs(ctx context.Context, p *store.Project) (*DiscoverAPIsResult, error) {
	allowPrivate := security.AllowPrivateTargets()
	baseURL := strings.TrimRight(strings.TrimSpace(p.AppURL), "/")

	allEndpoints, err := s.store.ListAPIEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	existingCount := 0
	for _, ep := range allEndpoints {
		if ep.ProjectID == p.ID {
			seen[normalizeEndpointKey(ep.Method, ep.URL)] = true
			existingCount++
		}
	}

	candidates := make([]discoverCandidate, 0, 16)
	sourcesUsed := make(map[string]bool)

	if baseURL != "" {
		parsedBase, uerr := security.ValidateHTTPURL(baseURL, allowPrivate)
		if uerr != nil {
			return nil, fmt.Errorf("invalid project app_url: %w", uerr)
		}
		candidates = append(candidates, discoverCandidate{
			Name:   p.Name + " · Home",
			URL:    baseURL,
			Method: "GET",
			Source: "app_url",
		})

		client := security.NewSafeHTTPClient(5*time.Second, allowPrivate)
		noRedirectClient := security.NewSafeHTTPClient(4*time.Second, allowPrivate)
		noRedirectClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}

		// 1. OpenAPI / Swagger JSON discovery
		for _, specPath := range []string{"/openapi.json", "/swagger.json", "/api/openapi.json", "/v3/api-docs"} {
			body, code, ok := fetchSmallBody(ctx, client, baseURL+specPath, 256*1024)
			if !ok || code < 200 || code >= 300 || isHTMLBody(body) {
				continue
			}
			var spec struct {
				Paths map[string]map[string]any `json:"paths"`
			}
			if json.Unmarshal([]byte(body), &spec) != nil || len(spec.Paths) == 0 {
				continue
			}
			var routes []string
			for route, methods := range spec.Paths {
				if strings.ContainsAny(route, "{}:*") {
					continue
				}
				if _, hasGet := methods["get"]; hasGet {
					routes = append(routes, route)
				} else if _, hasUpper := methods["GET"]; hasUpper {
					routes = append(routes, route)
				}
			}
			sort.Slice(routes, func(i, j int) bool {
				if len(routes[i]) != len(routes[j]) {
					return len(routes[i]) < len(routes[j])
				}
				return routes[i] < routes[j]
			})
			for i, route := range routes {
				if i >= 8 {
					break
				}
				if !strings.HasPrefix(route, "/") {
					route = "/" + route
				}
				candidates = append(candidates, discoverCandidate{
					Name:   fmt.Sprintf("%s · %s", p.Name, route),
					URL:    baseURL + route,
					Method: "GET",
					Source: "openapi",
				})
			}
			if len(routes) > 0 {
				break
			}
		}

		// 2. Standard JSON/text health endpoint probes (skip HTML SPA fallbacks)
		for _, hp := range []string{"/healthz", "/health", "/readyz", "/api/health", "/api/v1/health", "/api/status", "/status"} {
			body, code, ok := fetchSmallBody(ctx, noRedirectClient, baseURL+hp, 16*1024)
			if ok && code >= 200 && code < 300 && !isHTMLBody(body) {
				candidates = append(candidates, discoverCandidate{
					Name:   fmt.Sprintf("%s · %s", p.Name, hp),
					URL:    baseURL + hp,
					Method: "GET",
					Source: "health_probe",
				})
			}
		}

		// 3. Sitemap / robots page discovery (same host, non-asset pages)
		sitemapURLs := []string{baseURL + "/sitemap.xml"}
		if robotsBody, rcode, rok := fetchSmallBody(ctx, client, baseURL+"/robots.txt", 32*1024); rok && rcode == http.StatusOK {
			for _, line := range strings.Split(robotsBody, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(strings.ToLower(trimmed), "sitemap:") {
					sm := strings.TrimSpace(trimmed[len("sitemap:"):])
					if sm != "" {
						sitemapURLs = append([]string{sm}, sitemapURLs...)
					}
				}
			}
		}
		var pageURLs []string
		for _, smURL := range sitemapURLs {
			smBody, smCode, smOK := fetchSmallBody(ctx, client, smURL, 256*1024)
			if !smOK || smCode < 200 || smCode >= 300 {
				continue
			}
			matches := reSitemapLoc.FindAllStringSubmatch(smBody, 80)
			for _, m := range matches {
				if len(m) < 2 {
					continue
				}
				loc := strings.TrimSpace(m[1])
				lu, perr := url.Parse(loc)
				if perr != nil || !strings.EqualFold(lu.Host, parsedBase.Host) {
					continue
				}
				if hasAssetExt(lu.Path) {
					continue
				}
				cleanLoc := strings.TrimRight(loc, "/")
				if cleanLoc == baseURL {
					continue
				}
				pageURLs = append(pageURLs, cleanLoc)
			}
			if len(pageURLs) > 0 {
				break
			}
		}
		sort.Slice(pageURLs, func(i, j int) bool {
			di := strings.Count(pageURLs[i], "/")
			dj := strings.Count(pageURLs[j], "/")
			if di != dj {
				return di < dj
			}
			return len(pageURLs[i]) < len(pageURLs[j])
		})
		for i, purl := range pageURLs {
			if i >= 6 {
				break
			}
			label := purl
			if pu, perr := url.Parse(purl); perr == nil && pu.Path != "" {
				label = pu.Path
			}
			candidates = append(candidates, discoverCandidate{
				Name:   fmt.Sprintf("%s · %s", p.Name, label),
				URL:    purl,
				Method: "GET",
				Source: "sitemap",
			})
		}
	}

	// 4. Promote safe GET routes from recorded SDK telemetry
	if baseURL != "" {
		metrics, _ := s.store.ListAPIMetrics(ctx, p.ID)
		for _, m := range metrics {
			if !strings.EqualFold(m.Method, "GET") || strings.ContainsAny(m.Route, "{}:*") {
				continue
			}
			route := m.Route
			if !strings.HasPrefix(route, "/") {
				route = "/" + route
			}
			candidates = append(candidates, discoverCandidate{
				Name:   fmt.Sprintf("%s · %s", p.Name, route),
				URL:    baseURL + route,
				Method: "GET",
				Source: "sdk_telemetry",
			})
		}
	}

	addedCount := 0
	const maxNewEndpoints = 15
	for _, cand := range candidates {
		if addedCount >= maxNewEndpoints {
			break
		}
		key := normalizeEndpointKey(cand.Method, cand.URL)
		if seen[key] {
			continue
		}
		if _, err := security.ValidateHTTPURL(cand.URL, allowPrivate); err != nil {
			continue
		}
		_, err := s.store.CreateAPIEndpoint(ctx, store.APIEndpoint{
			ProjectID:      p.ID,
			Name:           cand.Name,
			URL:            cand.URL,
			Method:         cand.Method,
			IntervalSec:    60,
			ExpectedStatus: 200,
		})
		if err != nil {
			continue
		}
		seen[key] = true
		addedCount++
		sourcesUsed[cand.Source] = true
	}

	if addedCount > 0 {
		_ = s.store.EvaluateCompliance(ctx)
	}

	updatedAll, _ := s.store.ListAPIEndpoints(ctx)
	projectEndpoints := make([]store.APIEndpoint, 0)
	for _, ep := range updatedAll {
		if ep.ProjectID == p.ID {
			projectEndpoints = append(projectEndpoints, ep)
		}
	}
	sources := make([]string, 0, len(sourcesUsed))
	for src := range sourcesUsed {
		sources = append(sources, src)
	}
	sort.Strings(sources)

	return &DiscoverAPIsResult{
		AddedCount:    addedCount,
		ExistingCount: existingCount,
		TotalCount:    len(projectEndpoints),
		Sources:       sources,
		Endpoints:     projectEndpoints,
	}, nil
}

func fetchSmallBody(ctx context.Context, client *http.Client, targetURL string, maxBytes int64) (string, int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", 0, false
	}
	req.Header.Set("User-Agent", "Nodos-APIDiscover/1.0")
	resp, err := client.Do(req)
	if err != nil || resp == nil {
		return "", 0, false
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	return string(buf), resp.StatusCode, true
}

func hasAssetExt(p string) bool {
	low := strings.ToLower(p)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".css", ".js", ".xml", ".txt", ".pdf", ".woff", ".woff2"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}
