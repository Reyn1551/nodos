package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

// ProjectAuditCheck describes a single security, reliability, or maintenance check result.
type ProjectAuditCheck struct {
	ID       string `json:"id"`
	Category string `json:"category"` // Security | Reliability | Maintenance
	Title    string `json:"title"`
	Status   string `json:"status"` // pass | warn | fail
	Detail   string `json:"detail"`
	Fix      string `json:"fix,omitempty"`
	Minor    bool   `json:"minor,omitempty"` // costs fewer points

	// Accepted is set when an owner decided to live with this result. It then costs no points.
	Accepted       bool   `json:"accepted,omitempty"`
	AcceptedReason string `json:"accepted_reason,omitempty"`
}

// auditVersion changes whenever checks are added or scored differently, so an upgrade of Nodos
// is not reported as a project getting worse.
const auditVersion = 2

type ProjectAuditSummary struct {
	Pass int `json:"pass"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`

	Accepted int `json:"accepted"`
}

type ProjectAuditReport struct {
	Version   int                 `json:"version"`
	Score     int                 `json:"score"`
	Grade     string              `json:"grade"`
	CheckedAt time.Time           `json:"checked_at"`
	AppURL    string              `json:"app_url,omitempty"`
	Summary   ProjectAuditSummary `json:"summary"`
	Checks    []ProjectAuditCheck `json:"checks"`
}

var reEnvLine = regexp.MustCompile(`(?m)^[A-Za-z_][A-Za-z0-9_]{1,63}=`)

func (s *Server) handleAuditProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProject(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	report := s.runProjectAudit(r.Context(), p)
	s.audit(r, "project.audit", "project", p.ID, fmt.Sprintf("Audit score=%d grade=%s pass=%d warn=%d fail=%d", report.Score, report.Grade, report.Summary.Pass, report.Summary.Warn, report.Summary.Fail))
	writeJSON(w, http.StatusOK, report)
}

// runProjectAudit runs every production-readiness check for a project and stores the report.
func (s *Server) runProjectAudit(ctx context.Context, p *store.Project) ProjectAuditReport {
	checks := make([]ProjectAuditCheck, 0, 10)
	allowPrivate := security.AllowPrivateTargets()
	baseURL := strings.TrimRight(strings.TrimSpace(p.AppURL), "/")

	var liveResp *http.Response
	var liveLatencyMs int64
	var liveErr error

	// 1. Live URL reachability & latency
	if baseURL == "" {
		checks = append(checks, ProjectAuditCheck{
			ID:       "live_url",
			Category: "Reliability",
			Title:    "Live App URL & Reachability",
			Status:   "warn",
			Detail:   "No live application URL configured for HTTP health, TLS, and leak checks.",
			Fix:      "Set Live App URL (e.g. https://app.example.com) in the project settings to enable live security and uptime checks.",
		})
	} else if _, uerr := security.ValidateHTTPURL(baseURL, allowPrivate); uerr != nil {
		checks = append(checks, ProjectAuditCheck{
			ID:       "live_url",
			Category: "Reliability",
			Title:    "Live App URL & Reachability",
			Status:   "fail",
			Detail:   "Configured App URL is blocked or invalid: " + uerr.Error(),
			Fix:      "Update App URL to a valid public http:// or https:// endpoint.",
		})
	} else {
		client := security.NewSafeHTTPClient(6*time.Second, allowPrivate)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL, nil)
		req.Header.Set("User-Agent", "Nodos-ProjectAudit/1.0")
		start := time.Now()
		liveResp, liveErr = client.Do(req)
		liveLatencyMs = time.Since(start).Milliseconds()
		if liveResp != nil {
			defer liveResp.Body.Close()
		}
		if liveErr != nil {
			checks = append(checks, ProjectAuditCheck{
				ID:       "live_url",
				Category: "Reliability",
				Title:    "Live App URL & Reachability",
				Status:   "fail",
				Detail:   fmt.Sprintf("Endpoint %s did not respond: %v", baseURL, liveErr),
				Fix:      "Check that the app process, reverse proxy, or Cloudflare Tunnel is running and listening on the expected port.",
			})
		} else if liveResp.StatusCode >= 400 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "live_url",
				Category: "Reliability",
				Title:    "Live App URL & Reachability",
				Status:   "fail",
				Detail:   fmt.Sprintf("Endpoint returned HTTP %d in %d ms.", liveResp.StatusCode, liveLatencyMs),
				Fix:      "Inspect container logs and upstream service health; 4xx/5xx on root usually means startup failure or bad proxy config.",
			})
		} else if liveLatencyMs >= 1000 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "live_url",
				Category: "Reliability",
				Title:    "Live App URL & Reachability",
				Status:   "warn",
				Detail:   fmt.Sprintf("HTTP %d responded slowly (%d ms).", liveResp.StatusCode, liveLatencyMs),
				Fix:      "Profile slow database queries, cold starts, or uncached API calls causing >1s response time.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "live_url",
				Category: "Reliability",
				Title:    "Live App URL & Reachability",
				Status:   "pass",
				Detail:   fmt.Sprintf("HTTP %d OK in %d ms.", liveResp.StatusCode, liveLatencyMs),
			})
		}
	}

	// 2. HTTPS & HSTS check
	if baseURL == "" {
		checks = append(checks, ProjectAuditCheck{
			ID:       "https_hsts",
			Category: "Security",
			Title:    "HTTPS & HSTS Transport Security",
			Status:   "warn",
			Detail:   "Skipped because App URL is not set.",
			Fix:      "Configure an https:// URL so Nodos can verify TLS and HSTS enforcement.",
		})
	} else if !strings.HasPrefix(strings.ToLower(baseURL), "https://") {
		checks = append(checks, ProjectAuditCheck{
			ID:       "https_hsts",
			Category: "Security",
			Title:    "HTTPS & HSTS Transport Security",
			Status:   "fail",
			Detail:   "App URL uses unencrypted plain HTTP; credentials and tokens travel in cleartext.",
			Fix:      "Serve your app behind HTTPS (Cloudflare Tunnel, Caddy, or Nginx + Let's Encrypt) and enforce Strict-Transport-Security.",
		})
	} else if liveResp != nil && liveResp.Header.Get("Strict-Transport-Security") == "" {
		checks = append(checks, ProjectAuditCheck{
			ID:       "https_hsts",
			Category: "Security",
			Title:    "HTTPS & HSTS Transport Security",
			Status:   "warn",
			Detail:   "HTTPS active, but Strict-Transport-Security (HSTS) header is missing.",
			Fix:      "Enable HSTS (max-age=31536000; includeSubDomains) in your reverse proxy or Cloudflare SSL settings.",
		})
	} else if liveResp != nil {
		checks = append(checks, ProjectAuditCheck{
			ID:       "https_hsts",
			Category: "Security",
			Title:    "HTTPS & HSTS Transport Security",
			Status:   "pass",
			Detail:   "HTTPS and Strict-Transport-Security header are enabled.",
		})
	} else {
		checks = append(checks, ProjectAuditCheck{
			ID:       "https_hsts",
			Category: "Security",
			Title:    "HTTPS & HSTS Transport Security",
			Status:   "warn",
			Detail:   "HTTPS scheme configured, but header could not be verified while endpoint is unreachable.",
			Fix:      "Restore endpoint reachability and re-run the audit.",
		})
	}

	// 3. Browser Security Headers
	if liveResp == nil {
		checks = append(checks, ProjectAuditCheck{
			ID:       "sec_headers",
			Category: "Security",
			Title:    "Browser Security Headers",
			Status:   "warn",
			Detail:   "Unable to inspect HTTP response headers without a reachable App URL.",
			Fix:      "Set a reachable App URL and ensure nosniff, frame protection, and Referrer-Policy headers are returned.",
		})
	} else {
		var missing []string
		if !strings.EqualFold(liveResp.Header.Get("X-Content-Type-Options"), "nosniff") {
			missing = append(missing, "X-Content-Type-Options: nosniff")
		}
		xfo := liveResp.Header.Get("X-Frame-Options")
		csp := liveResp.Header.Get("Content-Security-Policy")
		if xfo == "" && !strings.Contains(strings.ToLower(csp), "frame-ancestors") {
			missing = append(missing, "X-Frame-Options or CSP frame-ancestors")
		}
		if liveResp.Header.Get("Referrer-Policy") == "" {
			missing = append(missing, "Referrer-Policy")
		}
		if len(missing) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "sec_headers",
				Category: "Security",
				Title:    "Browser Security Headers",
				Status:   "warn",
				Detail:   "Missing hardening headers: " + strings.Join(missing, ", "),
				Fix:      "Add security response headers in your framework middleware, Nginx, or Cloudflare Transform Rules to prevent clickjacking and MIME sniffing.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "sec_headers",
				Category: "Security",
				Title:    "Browser Security Headers",
				Status:   "pass",
				Detail:   "X-Content-Type-Options, clickjacking protection, and Referrer-Policy headers are present.",
			})
		}
	}

	// 4. Exposed .env & .git/HEAD Secret Leak Probe
	if baseURL == "" || liveErr != nil {
		checks = append(checks, ProjectAuditCheck{
			ID:       "secret_leak_probe",
			Category: "Security",
			Title:    "Exposed Secrets and Backup Files",
			Status:   "warn",
			Detail:   "Skipped because live App URL is missing or unreachable.",
			Fix:      "Set a reachable App URL so Nodos can verify that .env, .git and backup files are not publicly downloadable.",
		})
	} else {
		exposed := probeExposedFiles(ctx, baseURL, allowPrivate)
		if len(exposed) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "secret_leak_probe",
				Category: "Security",
				Title:    "Exposed Secrets and Backup Files",
				Status:   "fail",
				Detail:   "Anyone can download these files: " + strings.Join(exposed, ", "),
				Fix:      "Block dotfile access (location ~ /\\. { deny all; }) in your web server immediately, remove the files from the web root, and replace every key and password they contain.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "secret_leak_probe",
				Category: "Security",
				Title:    "Exposed Secrets and Backup Files",
				Status:   "pass",
				Detail:   fmt.Sprintf("None of %d common secret, backup and debug files is publicly readable.", len(exposedFiles)),
			})
		}
	}

	if liveResp != nil {
		checks = append(checks, liveSecurityChecks(ctx, baseURL, liveResp, allowPrivate, time.Now())...)
	}
	if baseURL != "" || p.ProjectType == "static" {
		checks = append(checks, s.uptimeCheck(ctx, p))
	}

	if p.ProjectType == "static" {
		// 5 (Static). CDN / Edge Caching & Compression Headers
		if liveResp == nil {
			checks = append(checks, ProjectAuditCheck{
				ID:       "edge_cache",
				Category: "Maintenance",
				Title:    "Edge CDN & Cache Headers",
				Status:   "warn",
				Detail:   "Unable to verify cache or CDN headers while App URL is unreachable.",
				Fix:      "Ensure Live App URL resolves and responds before re-running the audit.",
			})
		} else {
			cc := liveResp.Header.Get("Cache-Control")
			cfCache := liveResp.Header.Get("CF-Cache-Status")
			cfRay := liveResp.Header.Get("CF-Ray")
			if cc != "" || cfCache != "" || cfRay != "" {
				checks = append(checks, ProjectAuditCheck{
					ID:       "edge_cache",
					Category: "Maintenance",
					Title:    "Edge CDN & Cache Headers",
					Status:   "pass",
					Detail:   fmt.Sprintf("Edge headers active (Cache-Control: %s, CF-Cache: %s).", nonEmptyOr(cc, "default"), nonEmptyOr(cfCache, nonEmptyOr(cfRay, "direct"))),
				})
			} else {
				checks = append(checks, ProjectAuditCheck{
					ID:       "edge_cache",
					Category: "Maintenance",
					Title:    "Edge CDN & Cache Headers",
					Status:   "warn",
					Detail:   "No Cache-Control or Cloudflare edge cache headers detected.",
					Fix:      "Add cache rules in public/_headers or Cloudflare Cache Rules for static assets.",
				})
			}
		}

		// 7 (Static). Git Repository Linkage
		if strings.TrimSpace(p.RepoURL) == "" {
			checks = append(checks, ProjectAuditCheck{
				ID:       "source_hygiene",
				Category: "Maintenance",
				Title:    "Source Repository Tracking",
				Status:   "warn",
				Detail:   "Git repository URL is not recorded for this project.",
				Fix:      "Add your Git repository URL in the project settings for release traceability.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "source_hygiene",
				Category: "Maintenance",
				Title:    "Source Repository Tracking",
				Status:   "pass",
				Detail:   "Git repository tracked: " + p.RepoURL,
			})
		}
	} else {

		// 5. Linked VPS Node Health
		if len(p.NodeIDs) == 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "vps_health",
				Category: "Reliability",
				Title:    "Linked VPS Node Health",
				Status:   "warn",
				Detail:   "Project is not linked to any VPS node yet.",
				Fix:      "Assign your target VPS node in the project settings to correlate host CPU, RAM, and disk pressure with this app.",
			})
		} else {
			offlineCount := 0
			highPressure := []string{}
			for _, nid := range p.NodeIDs {
				node, nerr := s.store.GetNode(ctx, nid)
				if nerr != nil || !strings.EqualFold(node.Status, "online") {
					offlineCount++
					continue
				}
				if node.LatestMetrics != nil {
					if node.LatestMetrics.CPUPct >= 90 {
						highPressure = append(highPressure, fmt.Sprintf("%s CPU %.0f%%", node.Name, node.LatestMetrics.CPUPct))
					}
					if node.LatestMetrics.DiskUsedPct >= 85 {
						highPressure = append(highPressure, fmt.Sprintf("%s Disk %.0f%%", node.Name, node.LatestMetrics.DiskUsedPct))
					}
				}
			}
			if offlineCount > 0 {
				checks = append(checks, ProjectAuditCheck{
					ID:       "vps_health",
					Category: "Reliability",
					Title:    "Linked VPS Node Health",
					Status:   "fail",
					Detail:   fmt.Sprintf("%d linked VPS node(s) are offline or missing.", offlineCount),
					Fix:      "Inspect nodos-agent status on the target VPS and ensure outbound network connectivity.",
				})
			} else if len(highPressure) > 0 {
				checks = append(checks, ProjectAuditCheck{
					ID:       "vps_health",
					Category: "Reliability",
					Title:    "Linked VPS Node Health",
					Status:   "warn",
					Detail:   "High resource pressure on linked VPS: " + strings.Join(highPressure, ", "),
					Fix:      "Free disk space or inspect high-CPU processes/containers before the host degrades.",
				})
			} else {
				checks = append(checks, ProjectAuditCheck{
					ID:       "vps_health",
					Category: "Reliability",
					Title:    "Linked VPS Node Health",
					Status:   "pass",
					Detail:   fmt.Sprintf("%d linked VPS node(s) online within normal CPU/disk thresholds.", len(p.NodeIDs)),
				})
			}
		}

		// 6 & 7. Container Runtime Health & Memory Limits
		allContainers, _ := s.store.ListContainers(ctx, "")
		linkedCtrs := make([]string, 0)
		linkedRecords := make([]store.ContainerRecord, 0)
		unhealthyCtrs := make([]string, 0)
		restartingCtrs := make([]string, 0)
		unboundedMemCtrs := make([]string, 0)
		for _, c := range allContainers {
			matched := c.ProjectID == p.ID
			if !matched {
				for _, name := range p.Containers {
					if strings.EqualFold(strings.TrimPrefix(name, "/"), strings.TrimPrefix(c.Name, "/")) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
			linkedCtrs = append(linkedCtrs, c.Name)
			linkedRecords = append(linkedRecords, c)
			if !strings.EqualFold(c.State, "running") {
				unhealthyCtrs = append(unhealthyCtrs, fmt.Sprintf("%s (%s)", c.Name, c.State))
			} else if c.MemLimitMB <= 0 {
				unboundedMemCtrs = append(unboundedMemCtrs, c.Name)
			}
			if c.Restarts >= 3 {
				restartingCtrs = append(restartingCtrs, fmt.Sprintf("%s (%d restarts)", c.Name, c.Restarts))
			}
		}

		if len(linkedCtrs) == 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_health",
				Category: "Reliability",
				Title:    "Container Runtime & Crash Loops",
				Status:   "warn",
				Detail:   "No active Docker containers are mapped to this project yet.",
				Fix:      "Press \"Match containers\" on the Resources tab, map container names in the project settings, or label containers with nodos.project to detect crashes and restarts.",
			})
		} else if len(unhealthyCtrs) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_health",
				Category: "Reliability",
				Title:    "Container Runtime & Crash Loops",
				Status:   "fail",
				Detail:   "Stopped or unhealthy container(s): " + strings.Join(unhealthyCtrs, ", "),
				Fix:      "Open the Docker page or run `docker logs` to diagnose startup crashes and restart the failed service.",
			})
		} else if len(restartingCtrs) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_health",
				Category: "Reliability",
				Title:    "Container Runtime & Crash Loops",
				Status:   "warn",
				Detail:   "Containers with repeated restarts: " + strings.Join(restartingCtrs, ", "),
				Fix:      "Review container exit codes and OOM events (`dmesg | grep -i oom` or container logs) to stop crash loops.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_health",
				Category: "Reliability",
				Title:    "Container Runtime & Crash Loops",
				Status:   "pass",
				Detail:   fmt.Sprintf("All %d linked container(s) are running cleanly.", len(linkedCtrs)),
			})
		}

		if len(linkedCtrs) > 0 && len(unboundedMemCtrs) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_mem_limit",
				Category: "Reliability",
				Title:    "Container Memory Guards",
				Status:   "warn",
				Detail:   "Containers running without a memory limit cap: " + strings.Join(unboundedMemCtrs, ", "),
				Fix:      "Set `mem_limit` or `deploy.resources.limits.memory` in docker-compose.yml so a memory leak cannot freeze the whole VPS.",
			})
		} else if len(linkedCtrs) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "container_mem_limit",
				Category: "Reliability",
				Title:    "Container Memory Guards",
				Status:   "pass",
				Detail:   "Running containers have explicit memory bounds configured.",
			})
		}

		if chk := containerHardeningCheck(linkedRecords); chk != nil {
			checks = append(checks, *chk)
		}

		// 8. Database Backup Hygiene
		allDBs, _ := s.store.ListDatabases(ctx)
		var projectDBs int
		var staleBackups []string
		now := time.Now().UTC()
		for _, db := range allDBs {
			if db.ProjectID != p.ID {
				continue
			}
			projectDBs++
			if db.LastBackupAt == nil || now.Sub(*db.LastBackupAt) > 7*24*time.Hour {
				staleBackups = append(staleBackups, db.Name)
			}
		}
		if projectDBs == 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "db_backup",
				Category: "Maintenance",
				Title:    "Database Backup Hygiene",
				Status:   "warn",
				Detail:   "No database is linked to this project in Nodos Databases.",
				Fix:      "Press \"Find databases\" on the Resources tab (or register your Postgres/MySQL/Redis/SQLite under Databases) to track health and automated backups.",
			})
		} else if len(staleBackups) > 0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "db_backup",
				Category: "Maintenance",
				Title:    "Database Backup Hygiene",
				Status:   "fail",
				Detail:   "Database(s) missing a verified backup in the last 7 days: " + strings.Join(staleBackups, ", "),
				Fix:      "Open Databases, press Backup now, and check the error of the last attempt. Scheduled backups run automatically once the VPS agent is online.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "db_backup",
				Category: "Maintenance",
				Title:    "Database Backup Hygiene",
				Status:   "pass",
				Detail:   fmt.Sprintf("All %d linked database(s) have a recent backup within 7 days.", projectDBs),
			})
		}

		// 9. Runtime Errors & API 5xx Rate
		apiMetrics, _ := s.store.ListAPIMetrics(ctx, p.ID)
		allGroups, _ := s.store.ListErrorGroups(ctx, p.ID)
		errGroups := allGroups[:0]
		for _, g := range allGroups {
			if g.ResolvedAt == nil {
				errGroups = append(errGroups, g)
			}
		}
		var totalReqs, total5xx int64
		for _, m := range apiMetrics {
			totalReqs += m.TotalCount
			total5xx += m.Err5xx
		}
		errRate := 0.0
		if totalReqs > 0 {
			errRate = (float64(total5xx) / float64(totalReqs)) * 100
		}
		if len(errGroups) > 0 && errRate > 5.0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "runtime_errors",
				Category: "Reliability",
				Title:    "Runtime Errors & API 5xx Rate",
				Status:   "fail",
				Detail:   fmt.Sprintf("%d grouped runtime error(s) and %.1f%% 5xx rate across %d requests.", len(errGroups), errRate, totalReqs),
				Fix:      "Inspect stack traces in the APIs/Errors view or attach the Nodos SDK middleware if not yet integrated.",
			})
		} else if len(errGroups) > 0 || errRate >= 1.0 {
			checks = append(checks, ProjectAuditCheck{
				ID:       "runtime_errors",
				Category: "Reliability",
				Title:    "Runtime Errors & API 5xx Rate",
				Status:   "warn",
				Detail:   fmt.Sprintf("%d recorded error group(s), %.1f%% API 5xx rate.", len(errGroups), errRate),
				Fix:      "Open APIs & Errors, fix the cause, and press Resolve. A resolved error comes back if it happens again.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "runtime_errors",
				Category: "Reliability",
				Title:    "Runtime Errors & API 5xx Rate",
				Status:   "pass",
				Detail:   "Zero unhandled runtime error groups and nominal 5xx error rate.",
			})
		}

		// 10. Secrets Vault, Git Repo & Deployment Hygiene
		secrets, _ := s.store.ListSecrets(ctx, s.vault, p.ID, false)
		deps, _ := s.store.ListDeployments(ctx, p.ID)
		lastDeployFailed := len(deps) > 0 && strings.EqualFold(deps[0].Status, "failed")
		if lastDeployFailed {
			checks = append(checks, ProjectAuditCheck{
				ID:       "deploy_hygiene",
				Category: "Maintenance",
				Title:    "Secrets and release setup",
				Status:   "fail",
				Detail:   fmt.Sprintf("Latest deployment (%s) ended with status failed.", deps[0].CommitSHA),
				Fix:      "Review the latest Deploy Output log or roll back to the previous working commit.",
			})
		} else if len(secrets) == 0 || strings.TrimSpace(p.RepoURL) == "" {
			checks = append(checks, ProjectAuditCheck{
				ID:       "deploy_hygiene",
				Category: "Maintenance",
				Title:    "Secrets and release setup",
				Status:   "warn",
				Detail:   fmt.Sprintf("%d encrypted secret(s) stored in vault; Git repository: %s.", len(secrets), nonEmptyOr(p.RepoURL, "unset")),
				Fix:      "Store production API keys/DB credentials on the Secrets tab, encrypted, instead of hardcoding them in code, and link your Git repository.",
			})
		} else {
			checks = append(checks, ProjectAuditCheck{
				ID:       "deploy_hygiene",
				Category: "Maintenance",
				Title:    "Secrets and release setup",
				Status:   "pass",
				Detail:   fmt.Sprintf("%d encrypted secret(s) tracked, Git repo linked, and release history healthy.", len(secrets)),
			})
		}

		// 11 & 12. Server checkout drift and dependency vulnerabilities (read on the VPS by nodos-agent)
		checks = append(checks, s.inspectProjectChecks(ctx, p)...)
	}

	report := ProjectAuditReport{
		Version:   auditVersion,
		CheckedAt: time.Now().UTC(),
		AppURL:    baseURL,
		Checks:    checks,
	}
	s.scoreReport(ctx, p.ID, &report)
	_ = s.store.AddAuditScore(ctx, p.ID, store.AuditScore{At: report.CheckedAt, Score: report.Score, Warn: report.Summary.Warn, Fail: report.Summary.Fail})
	if raw, merr := json.Marshal(report); merr == nil {
		_ = s.store.SaveProjectAudit(ctx, p.ID, report.Score, string(raw))
		_ = s.store.EvaluateCompliance(ctx)
	}
	return report
}

// scoreReport marks accepted risks and computes the summary, score and grade.
func (s *Server) scoreReport(ctx context.Context, projectID string, rep *ProjectAuditReport) {
	dismissed, _ := s.store.ActiveDismissals(ctx)
	rep.Score, rep.Summary = 100, ProjectAuditSummary{}
	for i := range rep.Checks {
		c := &rep.Checks[i]
		d, accepted := dismissed[auditKey(projectID, c.ID)]
		c.Accepted, c.AcceptedReason = accepted && c.Status != "pass", ""
		switch {
		case c.Status == "pass":
			rep.Summary.Pass++
		case c.Accepted:
			c.AcceptedReason = d.Reason
			rep.Summary.Accepted++
		case c.Status == "fail":
			rep.Summary.Fail++
			rep.Score -= 18
		case c.Minor:
			rep.Summary.Warn++
			rep.Score -= 3
		default:
			rep.Summary.Warn++
			rep.Score -= 7
		}
	}
	rep.Score = max(rep.Score, 0)
	switch {
	case rep.Score >= 90:
		rep.Grade = "A"
	case rep.Score >= 80:
		rep.Grade = "B"
	case rep.Score >= 70:
		rep.Grade = "C"
	case rep.Score >= 55:
		rep.Grade = "D"
	default:
		rep.Grade = "F"
	}
}

// uptimeCheck reports the uptime monitors linked to a project.
func (s *Server) uptimeCheck(ctx context.Context, p *store.Project) ProjectAuditCheck {
	c := ProjectAuditCheck{ID: "synthetic_uptime", Category: "Reliability", Title: "24/7 Uptime Monitor"}
	endpoints, _ := s.store.ListAPIEndpoints(ctx)
	uptime, _ := s.store.UptimeSummaries(ctx, time.Now())
	total, worst := 0, 101.0
	var down []string
	for _, ep := range endpoints {
		if ep.ProjectID != p.ID || ep.Paused {
			continue
		}
		total++
		if ep.Status == "down" {
			down = append(down, ep.Name+": "+nonEmptyOr(ep.LastError, "no answer"))
		}
		if u, ok := uptime[ep.ID]; ok && u.Pct7d >= 0 {
			worst = min(worst, u.Pct7d)
		}
	}
	switch {
	case total == 0:
		c.Status = "warn"
		c.Detail = "No uptime monitor is running for this project."
		c.Fix = "Press \"Find checks\" on the Resources tab, or add the App URL under APIs, so Nodos checks it around the clock."
	case len(down) > 0:
		c.Status = "fail"
		c.Detail = "Down right now: " + strings.Join(down, "; ") + "."
		c.Fix = "Open APIs to see when it started and what the server answered."
	case worst < 99:
		c.Status = "warn"
		c.Detail = fmt.Sprintf("%d monitor(s) up now, but the weakest was up only %.2f%% of the last 7 days.", total, worst)
		c.Fix = "Open APIs and look at the outage list for a pattern, such as a restart at the same hour."
	default:
		c.Status = "pass"
		c.Detail = fmt.Sprintf("%d uptime monitor(s) running, none down.", total)
	}
	return c
}

func probeSensitivePath(ctx context.Context, client *http.Client, targetURL string) (body string, status int, ok bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", 0, false
	}
	req.Header.Set("User-Agent", "Nodos-ProjectAudit/1.0")
	resp, err := client.Do(req)
	if err != nil || resp == nil {
		return "", 0, false
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return string(buf), resp.StatusCode, true
}

func nonEmptyOr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
