package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

const deployCommandTimeout = 15 * time.Minute

var (
	reCommitSHA = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	reGitRef    = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)
)

// isCommitSHA reports whether s looks like a git commit hash (lowercase hex, 7-40 chars).
func isCommitSHA(s string) bool { return reCommitSHA.MatchString(s) }

// validBranch rejects refs git itself would reject or that could be read as options.
func validBranch(b string) bool {
	if !reGitRef.MatchString(b) || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.Contains(b, "..") || strings.Contains(b, "//") || strings.HasSuffix(b, ".lock") || strings.HasSuffix(b, ".") {
		return false
	}
	return true
}

// validateRemoteComposePath checks a compose path that lives on the VPS (always a POSIX path).
// The agent re-validates it against its own NODOS_COMPOSE_ROOTS and symlinks.
func validateRemoteComposePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsAny(p, "\x00\r\n") {
		return "", errors.New("compose path is required")
	}
	clean := path.Clean(p)
	if !path.IsAbs(clean) {
		return "", errors.New("compose path must be an absolute path on the VPS, for example /srv/myapp/docker-compose.yml")
	}
	switch strings.ToLower(path.Base(clean)) {
	case "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml":
	default:
		return "", errors.New("compose filename must be docker-compose.yml, docker-compose.yaml, compose.yml, or compose.yaml")
	}
	roots := composeRoots()
	for _, root := range roots {
		if clean == root || strings.HasPrefix(clean, strings.TrimSuffix(root, "/")+"/") {
			return clean, nil
		}
	}
	return "", fmt.Errorf("compose path must reside under allowed roots (%s); add more with NODOS_COMPOSE_ROOTS on both server and agent", strings.Join(roots, ", "))
}

// composeRoots mirrors the agent's default roots plus NODOS_COMPOSE_ROOTS, as POSIX paths.
func composeRoots() []string {
	roots := []string{"/srv", "/opt", "/home", "/var/apps"}
	for _, r := range strings.Split(os.Getenv("NODOS_COMPOSE_ROOTS"), ",") {
		r = strings.TrimSpace(r)
		if r == "" || !strings.HasPrefix(r, "/") {
			continue
		}
		roots = append(roots, path.Clean(r))
	}
	return roots
}

func (s *Server) handleDeployProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	var req struct {
		CommitSHA string `json:"commit_sha"`
		Branch    string `json:"branch"`
		Rollback  bool   `json:"rollback"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid deploy payload")
			return
		}
	}
	req.CommitSHA = strings.ToLower(cleanLine(req.CommitSHA))
	req.Branch = cleanLine(req.Branch)
	if req.CommitSHA != "" && !isCommitSHA(req.CommitSHA) {
		writeError(w, http.StatusBadRequest, "commit_sha must be a git commit hash (7-40 hex characters)")
		return
	}
	if req.Branch == "" {
		req.Branch = p.Branch
	}
	if req.Branch != "" && !validBranch(req.Branch) {
		writeError(w, http.StatusBadRequest, "branch name contains characters git does not allow")
		return
	}

	if strings.EqualFold(p.ProjectType, "static") {
		writeError(w, http.StatusConflict, "static/edge projects are deployed by their hosting provider (Cloudflare Pages, Vercel, Netlify); Nodos monitors them but does not deploy them")
		return
	}
	if len(p.NodeIDs) == 0 || strings.TrimSpace(p.ComposePath) == "" {
		writeError(w, http.StatusConflict, "deploy target is not configured: set the VPS node and the docker-compose.yml path in the project settings. Nothing was deployed.")
		return
	}
	composePath, err := validateRemoteComposePath(p.ComposePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	nodeID := p.NodeIDs[0]
	if !s.commander.IsNodeConnected(nodeID) {
		writeError(w, http.StatusServiceUnavailable, "the VPS agent for this project is offline. Nothing was deployed.")
		return
	}

	kind := "deploy"
	if req.Rollback {
		kind = "rollback"
		if req.CommitSHA == "" {
			req.CommitSHA = s.previousGoodCommit(r.Context(), p)
			if req.CommitSHA == "" {
				writeError(w, http.StatusConflict, "no earlier successful deployment with a known commit to roll back to")
				return
			}
		}
	}

	release, locked := s.acquireDeployLock(p.ID, p.Environment)
	if !locked {
		writeError(w, http.StatusConflict, "a deployment is already running for this project")
		return
	}

	actor := "system"
	if claims := auth.UserFromContext(r.Context()); claims != nil {
		actor = claims.Email
	}
	dep, err := s.store.RecordDeployment(r.Context(), store.Deployment{
		ProjectID:   p.ID,
		Environment: p.Environment,
		Kind:        kind,
		CommitSHA:   req.CommitSHA,
		Branch:      req.Branch,
		Status:      "running",
		TriggeredBy: actor,
		BuildLog:    fmt.Sprintf("[%s] %s requested by %s (branch %s%s)\n", time.Now().UTC().Format(time.RFC3339), kind, actor, nonEmptyOr(req.Branch, "current"), commitSuffix(req.CommitSHA)),
	})
	if err != nil {
		release()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "project.deploy", "project", p.ID, fmt.Sprintf("kind=%s commit=%s branch=%s deployment=%s", kind, req.CommitSHA, req.Branch, dep.ID))

	go func() {
		defer release()
		s.executeDeployment(s.bgCtx(), *p, *dep, nodeID, composePath)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"deployment": dep})
}

func commitSuffix(sha string) string {
	if sha == "" {
		return ""
	}
	return ", commit " + sha
}

func (s *Server) handleGetDeployment(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.GetDeployment(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "deployment not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployment": d})
}

// previousGoodCommit returns the commit of the newest successful deployment that is not the current one.
func (s *Server) previousGoodCommit(ctx context.Context, p *store.Project) string {
	deps, err := s.store.ListDeployments(ctx, p.ID)
	if err != nil {
		return ""
	}
	current := strings.ToLower(strings.TrimSpace(p.ActiveCommit))
	for _, d := range deps {
		if d.Status != "succeeded" || !isCommitSHA(d.CommitSHA) {
			continue
		}
		if current == "" {
			current = d.CommitSHA
			continue
		}
		if !sameCommit(d.CommitSHA, current) {
			return d.CommitSHA
		}
	}
	return ""
}

func sameCommit(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == "" || b == "" {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

type deployResult struct {
	PreviousCommit string `json:"previous_commit"`
	DeployedCommit string `json:"deployed_commit"`
	Git            bool   `json:"git"`
}

// runDeployCommand asks the agent to update the checkout and run docker compose.
func (s *Server) runDeployCommand(ctx context.Context, nodeID, composePath, commit, branch string) (*protocol.CommandResponse, deployResult, error) {
	var res deployResult
	resp, err := s.commander.SendCommand(ctx, nodeID, protocol.CommandRequest{
		Action:     "deploy_run",
		Target:     composePath,
		Args:       map[string]string{"commit_sha": commit, "branch": branch, "timeout_sec": fmt.Sprintf("%d", int(deployCommandTimeout.Seconds()))},
		TimeoutSec: int(deployCommandTimeout.Seconds()) + 30,
	})
	if err != nil {
		return nil, res, err
	}
	if len(resp.Data) > 0 {
		_ = json.Unmarshal(resp.Data, &res)
	}
	return resp, res, nil
}

func (s *Server) executeDeployment(ctx context.Context, p store.Project, dep store.Deployment, nodeID, composePath string) {
	var logb strings.Builder
	logb.WriteString(dep.BuildLog)
	finish := func(status string) {
		dep.Status = status
		dep.BuildLog = truncateLog(logb.String(), 200_000)
		if err := s.store.FinishDeployment(ctx, dep); err != nil {
			s.log.Error("could not store deployment result", "deployment", dep.ID, "err", err)
		}
		if s.hub != nil {
			s.hub.BroadcastLive("deployment_finished", map[string]any{"id": dep.ID, "project_id": p.ID, "status": status})
		}
	}

	resp, res, err := s.runDeployCommand(ctx, nodeID, composePath, dep.CommitSHA, dep.Branch)
	if err != nil {
		logb.WriteString("\n[nodos] agent did not complete the deploy: " + err.Error() + "\n")
		logb.WriteString("[nodos] the server may be in an intermediate state; check `docker compose ps` on the VPS.\n")
		finish("failed")
		s.notifyDeploy(ctx, p, dep, "critical", "Deploy failed", err.Error())
		return
	}
	logb.WriteString(resp.Stdout)
	if resp.Stderr != "" {
		logb.WriteString("\n" + resp.Stderr)
	}
	dep.PreviousCommit = res.PreviousCommit
	if res.DeployedCommit != "" {
		dep.CommitSHA = res.DeployedCommit
	}
	if !resp.Success {
		logb.WriteString("\n[nodos] deploy failed: " + resp.Error + "\n")
		finish("failed")
		s.notifyDeploy(ctx, p, dep, "critical", "Deploy failed", firstLineOf(resp.Error))
		return
	}

	healthOK, healthDetail := s.waitHealthy(ctx, p.AppURL, &logb)
	if healthOK {
		logb.WriteString("\n[nodos] deploy succeeded" + commitSuffix(dep.CommitSHA) + "\n")
		finish("succeeded")
		return
	}

	// Health check failed: roll back to the commit that was running before, when we know it.
	prev := res.PreviousCommit
	if !s.store.SettingBool(ctx, setAutoRollback, defAutoRollback) || prev == "" || sameCommit(prev, dep.CommitSHA) || dep.Kind == "auto-rollback" {
		reason := "auto-rollback is disabled"
		if prev == "" {
			reason = "the previous commit is unknown (no git checkout)"
		} else if sameCommit(prev, dep.CommitSHA) {
			reason = "the previous commit is the same as the deployed one"
		}
		logb.WriteString("\n[nodos] app is unhealthy after deploy and was not rolled back: " + reason + "\n")
		finish("failed")
		s.notifyDeploy(ctx, p, dep, "critical", "Deploy finished but the app is unhealthy", healthDetail+". Not rolled back: "+reason+".")
		return
	}

	logb.WriteString("\n[nodos] app is unhealthy after deploy, rolling back to " + prev + "\n")
	rbResp, rbRes, rbErr := s.runDeployCommand(ctx, nodeID, composePath, prev, "")
	if rbErr != nil || rbResp == nil || !rbResp.Success {
		msg := ""
		if rbErr != nil {
			msg = rbErr.Error()
		} else if rbResp != nil {
			msg = rbResp.Error + "\n" + rbResp.Stdout
		}
		logb.WriteString("[nodos] automatic rollback FAILED: " + msg + "\n")
		finish("failed")
		s.notifyDeploy(ctx, p, dep, "critical", "Deploy broke the app and automatic rollback failed", healthDetail+". The site may be down: check the VPS now.")
		return
	}
	logb.WriteString(rbResp.Stdout)
	rolledTo := prev
	if rbRes.DeployedCommit != "" {
		rolledTo = rbRes.DeployedCommit
	}
	healthAfter, _ := s.waitHealthy(ctx, p.AppURL, &logb)
	logb.WriteString(fmt.Sprintf("\n[nodos] rolled back to %s (healthy after rollback: %t)\n", rolledTo, healthAfter))
	finish("rolled_back")
	_ = s.store.SetProjectActiveCommit(ctx, p.ID, rolledTo)
	sev := "warning"
	body := fmt.Sprintf("%s. Nodos rolled back to %s and the app is healthy again.", healthDetail, shortSHA(rolledTo))
	if !healthAfter {
		sev = "critical"
		body = fmt.Sprintf("%s. Nodos rolled back to %s but the app is still unhealthy: check the VPS now.", healthDetail, shortSHA(rolledTo))
	}
	s.notifyDeploy(ctx, p, dep, sev, "Deploy rolled back automatically", body)
}

// healthPollInterval is the wait between post-deploy health probes (shortened in tests).
var healthPollInterval = 5 * time.Second

// waitHealthy polls the project URL after a deploy; it needs two good answers in a row.
func (s *Server) waitHealthy(ctx context.Context, appURL string, logb *strings.Builder) (bool, string) {
	appURL = strings.TrimSpace(appURL)
	timeout := time.Duration(clampInt(s.store.SettingInt(ctx, setHealthTimeoutSec, defHealthTimeoutSec), 0, 600)) * time.Second
	if appURL == "" || timeout == 0 {
		logb.WriteString("\n[nodos] post-deploy health check skipped (no app URL set in the project settings)\n")
		return true, "no health check"
	}
	allowPrivate := security.AllowPrivateTargets()
	if _, err := security.ValidateHTTPURL(appURL, allowPrivate); err != nil {
		logb.WriteString("\n[nodos] post-deploy health check skipped: " + err.Error() + "\n")
		return true, "health check skipped"
	}
	client := security.NewSafeHTTPClient(10*time.Second, allowPrivate)
	deadline := time.Now().Add(timeout)
	good := 0
	last := "no response"
	logb.WriteString(fmt.Sprintf("\n[nodos] checking %s for up to %s\n", appURL, timeout))
	for {
		code, err := probeOnce(ctx, client, appURL)
		switch {
		case err != nil:
			good = 0
			last = "unreachable: " + err.Error()
		case code >= 500:
			good = 0
			last = fmt.Sprintf("HTTP %d", code)
		default:
			good++
			last = fmt.Sprintf("HTTP %d", code)
			if good >= 2 {
				logb.WriteString("[nodos] health check passed (" + last + ")\n")
				return true, last
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			logb.WriteString("[nodos] health check failed: " + last + "\n")
			return false, appURL + " answered " + last
		}
		select {
		case <-ctx.Done():
			return false, "cancelled"
		case <-time.After(healthPollInterval):
		}
	}
}

func probeOnce(ctx context.Context, client *http.Client, u string) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Nodos-DeployCheck/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func (s *Server) notifyDeploy(ctx context.Context, p store.Project, dep store.Deployment, severity, title, body string) {
	s.notifier.Enqueue(ctx, nil, monitor.Message{
		Severity: severity,
		Title:    fmt.Sprintf("%s: %s", title, p.Name),
		Body:     fmt.Sprintf("%s\nBranch %s%s. Open Projects > %s > Deploy for the full log.", body, nonEmptyOr(dep.Branch, "current"), commitSuffix(shortSHA(dep.CommitSHA)), p.Name),
		Target:   p.Name,
	})
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func truncateLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "[log truncated, showing the last part]\n" + s[len(s)-max:]
}
