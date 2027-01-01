package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/posture"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

// processHostSecurity stores a snapshot from an agent and reports what changed since the last one.
func (s *Server) processHostSecurity(ctx context.Context, nodeID string, cur protocol.HostSecurity) {
	prev, err := s.store.SwapHostSecurity(ctx, nodeID, cur)
	if err != nil {
		s.log.Warn("could not store security snapshot", "node_id", nodeID, "err", err)
		return
	}
	name := nodeID
	if n, err := s.store.GetNode(ctx, nodeID); err == nil {
		name = n.Name
	}

	// The first snapshot with a readable log only teaches Nodos which addresses are normal.
	learning := prev == nil || !prev.SSHLogRead
	for _, l := range cur.AcceptedLogins {
		isNew, err := s.store.RememberSSHSource(ctx, nodeID, l.User, l.IP)
		if err != nil || !isNew || learning {
			continue
		}
		s.raiseSecurityEvent(ctx, store.SecurityEvent{Kind: "ssh_login_new_ip", Severity: "warning", NodeID: nodeID,
			Title:  fmt.Sprintf("New SSH login source on %s: %s from %s", name, l.User, l.IP),
			Detail: fmt.Sprintf("First login by %s from this address, last seen %s. If this was not you, remove the key or password it used and check the server.", l.User, l.LastAt.Format("2006-01-02 15:04 MST"))})
	}

	s.reportNewSSHKeys(ctx, nodeID, name, prev, cur)

	if prev == nil || len(prev.ListeningPorts) == 0 {
		return
	}
	was := map[string]bool{}
	for _, p := range prev.ListeningPorts {
		if p.Public {
			was[p.Proto+strconv.Itoa(p.Port)] = true
		}
	}
	recent := map[string]bool{}
	if events, err := s.store.ListSecurityEvents(ctx, time.Now().Add(-7*24*time.Hour), 200); err == nil {
		for _, e := range events {
			recent[e.NodeID+e.Title] = true
		}
	}
	for _, p := range cur.ListeningPorts {
		if !p.Public || was[p.Proto+strconv.Itoa(p.Port)] {
			continue
		}
		e := store.SecurityEvent{Kind: "port_opened", Severity: "warning", NodeID: nodeID,
			Title:  fmt.Sprintf("Port %d/%s is now open to the network on %s", p.Port, p.Proto, name),
			Detail: fmt.Sprintf("Process: %s. If you did not start this service, find out what it is before anything else.", nonEmptyOr(p.Process, "unknown"))}
		// A service that restarts during a sample would otherwise be reported again and again.
		if !recent[nodeID+e.Title] {
			s.raiseSecurityEvent(ctx, e)
		}
	}
}

// reportNewSSHKeys raises an event for each key that can log in now and could not before. Adding a key is the
// usual way to keep access after a break-in, and nothing on the server announces it.
func (s *Server) reportNewSSHKeys(ctx context.Context, nodeID, name string, prev *protocol.HostSecurity, cur protocol.HostSecurity) {
	if prev == nil || !prev.SSHKeysRead || !cur.SSHKeysRead {
		return // nothing complete to compare with
	}
	known := map[string]bool{}
	for _, k := range prev.SSHKeys {
		known[k.User+" "+k.Fingerprint] = true
	}
	for _, k := range cur.SSHKeys {
		id := k.User + " " + k.Fingerprint
		if known[id] {
			continue
		}
		known[id] = true
		s.raiseSecurityEvent(ctx, store.SecurityEvent{Kind: "ssh_key_added", Severity: "warning", NodeID: nodeID,
			Title: fmt.Sprintf("New SSH key can log in as %s on %s", k.User, name),
			Detail: fmt.Sprintf("%s %s, comment: %s. If you did not add it, remove the line from ~/.ssh/authorized_keys of %s and check who logged in.",
				k.Type, k.Fingerprint, nonEmptyOr(cleanLine(k.Comment), "none"), k.User)})
	}
}

type securityFinding struct {
	posture.Finding
	Key      string           `json:"key"`
	Accepted *store.Dismissal `json:"accepted,omitempty"`
}

type hostSecurityView struct {
	NodeID        string                 `json:"node_id"`
	Name          string                 `json:"name"`
	Status        string                 `json:"status"`
	AgentVersion  string                 `json:"agent_version"`
	AgentOutdated bool                   `json:"agent_outdated"`
	Snapshot      *protocol.HostSecurity `json:"snapshot,omitempty"`
	Updates       *protocol.UpdateStatus `json:"updates,omitempty"`
	Findings      []securityFinding      `json:"findings"`
}

type projectSecurityView struct {
	ProjectID   string              `json:"project_id"`
	Name        string              `json:"name"`
	AppURL      string              `json:"app_url,omitempty"`
	Score       int                 `json:"score"`
	LastAuditAt *time.Time          `json:"last_audit_at,omitempty"`
	Checks      []ProjectAuditCheck `json:"checks"` // security checks that did not pass
	Passed      int                 `json:"passed"`
}

type accountSecurityView struct {
	TwoFactor         bool `json:"two_factor"`
	RecoveryCodesLeft int  `json:"recovery_codes_left"`
	WeakPassword      bool `json:"weak_password"`
	Sessions          int  `json:"sessions"`
	FailedLogins24h   int  `json:"failed_logins_24h"`
}

func (s *Server) handleSecurity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dismissed, err := s.store.ActiveDismissals(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	containers, _ := s.store.ListContainers(ctx, "")
	counts := map[string]int{"critical": 0, "warning": 0, "info": 0, "accepted": 0}

	hosts := make([]hostSecurityView, 0, len(nodes))
	for _, n := range nodes {
		v := hostSecurityView{NodeID: n.ID, Name: n.Name, Status: n.Status, AgentVersion: n.AgentVersion,
			AgentOutdated: agentOutdated(n.AgentVersion), Snapshot: n.Security, Updates: n.Updates, Findings: []securityFinding{}}
		for _, f := range monitor.NodeFindings(n, containers) {
			sf := securityFinding{Finding: f, Key: monitor.FindingKey(n.ID, f.ID)}
			if d, ok := dismissed[sf.Key]; ok {
				sf.Accepted = &d
				counts["accepted"]++
			} else {
				counts[f.Severity]++
			}
			v.Findings = append(v.Findings, sf)
		}
		hosts = append(hosts, v)
	}

	projects, _ := s.store.ListProjects(ctx)
	projectViews := make([]projectSecurityView, 0, len(projects))
	for _, lp := range projects {
		v := projectSecurityView{ProjectID: lp.ID, Name: lp.Name, AppURL: lp.AppURL, Score: lp.HealthScore, LastAuditAt: lp.LastAuditAt, Checks: []ProjectAuditCheck{}}
		if p, err := s.store.GetProject(ctx, lp.ID); err == nil {
			if rep, ok := decodeAudit(p.LastAuditJSON); ok {
				for _, c := range rep.Checks {
					switch {
					case c.Category != "Security":
					case c.Status == "pass":
						v.Passed++
					case c.Accepted:
						counts["accepted"]++
						v.Checks = append(v.Checks, c)
					default:
						if c.Status == "fail" {
							counts["critical"]++
						} else {
							counts["warning"]++
						}
						v.Checks = append(v.Checks, c)
					}
				}
			}
		}
		projectViews = append(projectViews, v)
	}

	claims := auth.UserFromContext(ctx)
	account := accountSecurityView{WeakPassword: s.weakAdmin.Load()}
	if u, err := s.store.GetUserByID(ctx, claims.UserID); err == nil {
		account.TwoFactor = u.TOTPEnabled
	}
	account.RecoveryCodesLeft, _ = s.store.CountRecoveryCodes(ctx, claims.UserID)
	if sessions, err := s.store.ListSessions(ctx, claims.UserID); err == nil {
		account.Sessions = len(sessions)
	}
	account.FailedLogins24h, _ = s.store.CountAuditActions(ctx, "auth.login_failed", time.Now().Add(-24*time.Hour))

	events, err := s.store.ListSecurityEvents(ctx, time.Now().AddDate(0, 0, -30), 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts": counts, "hosts": hosts, "projects": projectViews, "account": account, "events": events,
		"agent_version": protocol.AgentVersion,
	})
}

// agentOutdated compares dotted versions; an unreadable version counts as outdated only when present.
func agentOutdated(v string) bool {
	if v == "" {
		return false
	}
	have, want := strings.Split(strings.TrimPrefix(v, "v"), "."), strings.Split(protocol.AgentVersion, ".")
	for i := range want {
		h := 0
		if i < len(have) {
			h, _ = strconv.Atoi(have[i])
		}
		if n, _ := strconv.Atoi(want[i]); h != n {
			return h < n
		}
	}
	return false
}

const (
	inboxKeyPrefix = "inbox:"
	auditKeyPrefix = "audit:"
)

// handleDismiss hides an inbox item for some days, or accepts the risk of a security finding.
func (s *Server) handleDismiss(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key    string `json:"key"`
		Reason string `json:"reason"`
		Days   int    `json:"days"` // 0 = until restored
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil || len(req.Key) > 400 {
		writeError(w, http.StatusBadRequest, "invalid payload")
		return
	}
	reason := cleanLine(req.Reason)
	if len(reason) > 300 {
		reason = reason[:300]
	}
	claims := auth.UserFromContext(r.Context())
	switch {
	case strings.HasPrefix(req.Key, inboxKeyPrefix):
		if req.Days < 1 || req.Days > 30 {
			writeError(w, http.StatusBadRequest, "days must be between 1 and 30")
			return
		}
	case strings.HasPrefix(req.Key, "finding:"), strings.HasPrefix(req.Key, auditKeyPrefix):
		if claims.Role != "owner" && claims.Role != "admin" {
			writeError(w, http.StatusForbidden, "only an owner or admin can accept a risk")
			return
		}
		if reason == "" {
			writeError(w, http.StatusBadRequest, "write down why this risk is acceptable")
			return
		}
		if req.Days < 0 || req.Days > 365 {
			writeError(w, http.StatusBadRequest, "days must be between 0 and 365")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "unknown item")
		return
	}
	var until time.Time
	if req.Days > 0 {
		until = time.Now().AddDate(0, 0, req.Days)
	}
	if err := s.store.Dismiss(r.Context(), req.Key, reason, claims.Email, until); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.rescoreAudit(r.Context(), req.Key)
	s.audit(r, "security.dismiss", "finding", req.Key, fmt.Sprintf("days=%d reason=%s", req.Days, reason))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRestoreDismissed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil || req.Key == "" {
		writeError(w, http.StatusBadRequest, "key is required")
		return
	}
	if err := s.store.Restore(r.Context(), req.Key); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.rescoreAudit(r.Context(), req.Key)
	s.audit(r, "security.restore", "finding", req.Key, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func decodeAudit(raw string) (ProjectAuditReport, bool) {
	var rep ProjectAuditReport
	return rep, raw != "" && json.Unmarshal([]byte(raw), &rep) == nil
}

func auditKey(projectID, checkID string) string { return auditKeyPrefix + projectID + ":" + checkID }

// rescoreAudit applies a changed risk decision to the stored report, so the score is right without a new audit.
func (s *Server) rescoreAudit(ctx context.Context, key string) {
	projectID, _, ok := strings.Cut(strings.TrimPrefix(key, auditKeyPrefix), ":")
	if !ok || !strings.HasPrefix(key, auditKeyPrefix) {
		return
	}
	p, err := s.store.GetProject(ctx, projectID)
	if err != nil {
		return
	}
	rep, ok := decodeAudit(p.LastAuditJSON)
	if !ok {
		return
	}
	s.scoreReport(ctx, p.ID, &rep)
	if raw, err := json.Marshal(rep); err == nil {
		_ = s.store.UpdateProjectAuditReport(ctx, p.ID, rep.Score, string(raw))
	}
}
