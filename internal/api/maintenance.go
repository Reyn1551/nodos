package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

// ---------- Project inspection on the VPS (checkout drift + dependency audit) ----------

type depAuditResult struct {
	Ecosystem string `json:"ecosystem"`
	Tool      string `json:"tool"`
	Status    string `json:"status"` // ok | vulns | skipped | error
	Critical  int    `json:"critical"`
	High      int    `json:"high"`
	Moderate  int    `json:"moderate"`
	Low       int    `json:"low"`
	Total     int    `json:"total"`
	Detail    string `json:"detail"`
}

type projectInspectResult struct {
	Git         bool             `json:"git"`
	Branch      string           `json:"branch"`
	Head        string           `json:"head"`
	DirtyFiles  int              `json:"dirty_files"`
	DirtySample []string         `json:"dirty_sample"`
	Deps        []depAuditResult `json:"deps"`
}

// inspectProjectChecks asks the agent to look at the project checkout and run dependency audits.
func (s *Server) inspectProjectChecks(ctx context.Context, p *store.Project) []ProjectAuditCheck {
	if len(p.NodeIDs) == 0 || strings.TrimSpace(p.ComposePath) == "" {
		return nil
	}
	composePath, err := validateRemoteComposePath(p.ComposePath)
	if err != nil || !s.commander.IsNodeConnected(p.NodeIDs[0]) {
		return nil
	}
	resp, err := s.commander.SendCommand(ctx, p.NodeIDs[0], protocol.CommandRequest{
		Action:     "project_inspect",
		Target:     composePath,
		TimeoutSec: 180,
	})
	if err != nil || resp == nil || !resp.Success {
		msg := "unknown error"
		if err != nil {
			msg = err.Error()
		} else if resp != nil {
			msg = resp.Error
		}
		return []ProjectAuditCheck{{
			ID: "dependency_vulns", Category: "Security", Title: "Dependency Vulnerabilities", Status: "warn",
			Detail: "Could not inspect the project on the VPS: " + msg,
			Fix:    "Update nodos-agent on the VPS to the latest version so it can run dependency audits.",
		}}
	}
	var res projectInspectResult
	_ = json.Unmarshal(resp.Data, &res)
	checks := []ProjectAuditCheck{}

	switch {
	case !res.Git:
		checks = append(checks, ProjectAuditCheck{
			ID: "server_checkout", Category: "Maintenance", Title: "Deploy Checkout on the Server", Status: "warn",
			Detail: "The compose folder is not a git checkout, so Nodos cannot deploy a specific commit or roll back.",
			Fix:    "On the VPS, clone your repository into the compose folder (git clone <repo> " + strings.TrimSuffix(composePath, "/"+lastPathElem(composePath)) + ").",
		})
	case res.DirtyFiles > 0:
		checks = append(checks, ProjectAuditCheck{
			ID: "server_checkout", Category: "Maintenance", Title: "Deploy Checkout on the Server", Status: "fail",
			Detail: fmt.Sprintf("%d file(s) were edited directly on the server (%s). The next deploy will stop because git will not overwrite them.", res.DirtyFiles, strings.Join(res.DirtySample, ", ")),
			Fix:    "Copy those edits into your repository and push them, then run `git stash` (or `git checkout -- .`) in the compose folder on the VPS.",
		})
	default:
		checks = append(checks, ProjectAuditCheck{
			ID: "server_checkout", Category: "Maintenance", Title: "Deploy Checkout on the Server", Status: "pass",
			Detail: fmt.Sprintf("Clean git checkout on branch %s at %s.", nonEmptyOr(res.Branch, "(detached)"), shortSHA(res.Head)),
		})
	}

	var crit, high, mod, low, audited, skipped int
	var details, skippedTools []string
	for _, d := range res.Deps {
		switch d.Status {
		case "ok":
			audited++
		case "vulns":
			audited++
			crit += d.Critical
			high += d.High
			mod += d.Moderate
			low += d.Low
			details = append(details, fmt.Sprintf("%s (%s): %d critical, %d high, %d moderate, %d low", d.Ecosystem, d.Tool, d.Critical, d.High, d.Moderate, d.Low))
		default:
			skipped++
			skippedTools = append(skippedTools, d.Ecosystem+": "+d.Detail)
		}
	}
	if len(res.Deps) == 0 {
		return checks
	}
	c := ProjectAuditCheck{ID: "dependency_vulns", Category: "Security", Title: "Dependency Vulnerabilities"}
	switch {
	case crit+high > 0:
		c.Status = "fail"
		c.Detail = strings.Join(details, "; ")
		c.Fix = "Update the affected packages (npm audit fix, go get -u <module>, pip install -U <pkg>), run your tests, and deploy."
	case mod+low > 0:
		c.Status = "warn"
		c.Detail = strings.Join(details, "; ")
		c.Fix = "Schedule a dependency update; nothing critical is open right now."
	case audited > 0:
		c.Status = "pass"
		c.Detail = fmt.Sprintf("No known vulnerabilities in %d audited dependency set(s).", audited)
	default:
		c.Status = "warn"
		c.Detail = "Dependencies were found but no audit tool is installed on the VPS: " + strings.Join(skippedTools, "; ")
		c.Fix = "Install the matching tool on the VPS (npm ships with Node.js, `go install golang.org/x/vuln/cmd/govulncheck@latest`, `pipx install pip-audit`)."
	}
	if c.Status != "warn" && skipped > 0 {
		c.Detail += " Skipped: " + strings.Join(skippedTools, "; ")
	}
	return append(checks, c)
}

func lastPathElem(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// ---------- Scheduled audits ----------

// runScheduledAudits re-audits projects whose last audit is older than the interval and reports regressions.
func (s *Server) runScheduledAudits(ctx context.Context, now time.Time) {
	hours := clampInt(s.store.SettingInt(ctx, setAuditInterval, defAuditInterval), 0, 720)
	if hours == 0 {
		return
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return
	}
	done := 0
	for _, lp := range projects {
		if done >= 3 { // spread the work: at most 3 audits per minute
			return
		}
		if lp.LastAuditAt != nil && now.Sub(*lp.LastAuditAt) < time.Duration(hours)*time.Hour {
			continue
		}
		if strings.TrimSpace(lp.AppURL) == "" && len(lp.NodeIDs) == 0 {
			continue
		}
		p, err := s.store.GetProject(ctx, lp.ID)
		if err != nil {
			continue
		}
		var prev ProjectAuditReport
		hadPrev := p.LastAuditAt != nil && json.Unmarshal([]byte(p.LastAuditJSON), &prev) == nil
		auditCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		rep := s.runProjectAudit(auditCtx, p)
		cancel()
		done++
		_ = s.store.AppendAuditLog(ctx, "system", "system", "", "project.audit_scheduled", "project", p.ID, fmt.Sprintf("score=%d grade=%s", rep.Score, rep.Grade))
		if !hadPrev {
			continue
		}
		regressions := newFailures(prev, rep)
		sameChecks := prev.Version == rep.Version
		if (sameChecks && prev.Score-rep.Score >= 10) || len(regressions) > 0 {
			body := fmt.Sprintf("Health score %d → %d (grade %s).", prev.Score, rep.Score, rep.Grade)
			for i, c := range regressions {
				if i == 4 {
					break
				}
				body += fmt.Sprintf("\n• %s: %s", c.Title, c.Detail)
				if c.Fix != "" && i == 0 {
					body += "\n  Fix: " + c.Fix
				}
			}
			s.notifier.Enqueue(ctx, nil, monitor.Message{Severity: "warning", Title: "Project health dropped: " + p.Name, Body: body, Target: p.Name})
		}
	}
}

func newFailures(prev, cur ProjectAuditReport) []ProjectAuditCheck {
	was := map[string]string{}
	for _, c := range prev.Checks {
		was[c.ID] = c.Status
	}
	var out []ProjectAuditCheck
	for _, c := range cur.Checks {
		if c.Status != "fail" || c.Accepted || was[c.ID] == "fail" {
			continue
		}
		// A check that is new in this version of Nodos says nothing about a change in the project.
		if was[c.ID] == "" && prev.Version != cur.Version {
			continue
		}
		out = append(out, c)
	}
	return out
}

// ---------- Maintenance inbox ----------

// InboxItem is one thing the owner should look at, with the fix spelled out.
type InboxItem struct {
	ID       string     `json:"id"`
	Severity string     `json:"severity"` // critical | warning | info
	Category string     `json:"category"`
	Title    string     `json:"title"`
	Detail   string     `json:"detail,omitempty"`
	Fix      string     `json:"fix,omitempty"`
	Page     string     `json:"page"` // UI page that fixes it
	TargetID string     `json:"target_id,omitempty"`
	Since    *time.Time `json:"since,omitempty"`
	// Dismissible items can be hidden for a few days. Critical ones always stay visible.
	Dismissible bool `json:"dismissible"`
}

type inboxSummary struct {
	NodesOnline       int `json:"nodes_online"`
	NodesTotal        int `json:"nodes_total"`
	Projects          int `json:"projects"`
	OpenIncidents     int `json:"open_incidents"`
	BackupsOK24h      int `json:"backups_ok_24h"`
	BackupsFailed24h  int `json:"backups_failed_24h"`
	DatabasesTotal    int `json:"databases_total"`
	DatabasesBackedUp int `json:"databases_backed_up_36h"`
}

type inboxPayload struct {
	Items   []InboxItem    `json:"items"`
	Counts  map[string]int `json:"counts"`
	Summary inboxSummary   `json:"summary"`
	Hidden  []InboxItem    `json:"hidden"` // dismissed for now
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildInbox(r.Context(), time.Now().UTC()))
}

func sevRank(s string) int {
	switch s {
	case "critical":
		return 0
	case "warning":
		return 1
	}
	return 2
}

func (s *Server) buildInbox(ctx context.Context, now time.Time) inboxPayload {
	items := []InboxItem{}
	add := func(it InboxItem) { items = append(items, it) }
	var sum inboxSummary

	if !s.notifier.HasChannel(ctx) {
		add(InboxItem{ID: "setup:notify", Severity: "warning", Category: "setup", Page: "settings",
			Title:  "Nobody gets told when something breaks",
			Detail: "No notification channel is set, so alerts, failed backups and failed deploys only show up in this dashboard.",
			Fix:    "Open Settings and add a Telegram, Discord, Slack or webhook channel, then press Send test."})
	}
	if s.weakAdmin.Load() {
		add(InboxItem{ID: "security:default-password", Severity: "critical", Category: "security", Page: "account",
			Title:  "An admin account still uses the published default password",
			Detail: "nodos-admin-123 is printed in old versions of the README; anyone who finds this dashboard can log in.",
			Fix:    "Open Account Security (shield icon) and change the password now."})
	}
	if users, err := s.store.ListUsers(ctx); err == nil {
		for _, u := range users {
			if u.Role == "owner" && !u.TOTPEnabled {
				add(InboxItem{ID: "security:2fa:" + u.ID, Severity: "info", Category: "security", Page: "account",
					Title: "Two-factor login is off for " + u.Email,
					Fix:   "Open Account Security and enable 2FA with any authenticator app."})
			}
			if u.TOTPEnabled {
				if left, err := s.store.CountRecoveryCodes(ctx, u.ID); err == nil && left <= 2 {
					add(InboxItem{ID: "security:recovery:" + u.ID, Severity: "info", Category: "security", Page: "account",
						Title: fmt.Sprintf("%s has %d recovery codes left", u.Email, left),
						Fix:   "Create a new set in Account Security. Without them, a lost phone locks you out."})
				}
			}
		}
	}

	dismissed, _ := s.store.ActiveDismissals(ctx)
	containers, _ := s.store.ListContainers(ctx, "")
	nodes, _ := s.store.ListNodes(ctx)
	sum.NodesTotal = len(nodes)
	for _, n := range nodes {
		var open []string
		for _, f := range monitor.NodeFindings(n, containers) {
			if _, accepted := dismissed[monitor.FindingKey(n.ID, f.ID)]; !accepted && f.Severity != "info" {
				open = append(open, f.Title)
			}
		}
		if len(open) > 0 {
			add(InboxItem{ID: "security:host:" + n.ID, Severity: "warning", Category: "security", Page: "security", TargetID: n.ID,
				Title:  fmt.Sprintf("%d security finding(s) on %s", len(open), n.Name),
				Detail: strings.Join(open, "; "),
				Fix:    "Open Security: every finding comes with the command that fixes it."})
		}
		if n.Status == "online" && agentOutdated(n.AgentVersion) {
			add(InboxItem{ID: "updates:agent:" + n.ID, Severity: "info", Category: "updates", Page: "vps", TargetID: n.ID,
				Title: fmt.Sprintf("Agent on %s is version %s, the current one is %s", n.Name, n.AgentVersion, protocol.AgentVersion),
				Fix:   "Run on the server: " + agentUpdateCommand() + " (for an agent in Docker, rebuild and recreate its container)."})
		}
		if n.Status == "online" {
			sum.NodesOnline++
		}
		if n.Updates != nil && n.Updates.RebootRequired {
			add(InboxItem{ID: "updates:reboot:" + n.ID, Severity: "info", Category: "updates", Page: "vps", TargetID: n.ID,
				Title: n.Name + " needs a reboot to finish installing updates",
				Fix:   "Reboot it in a quiet hour (sudo reboot); containers with restart policies come back on their own."})
		}
	}

	events, _ := s.store.ListSecurityEvents(ctx, now.Add(-72*time.Hour), 20)
	for _, e := range events {
		if e.Kind != "ssh_login_new_ip" && e.Kind != "port_opened" {
			continue
		}
		t := e.CreatedAt
		add(InboxItem{ID: "event:" + e.ID, Severity: "warning", Category: "security", Page: "security", TargetID: e.NodeID, Since: &t,
			Title: e.Title, Detail: e.Detail, Fix: "Hide this item if you recognize it."})
	}

	incidents, _ := s.store.ListIncidents(ctx, "all")
	for _, inc := range incidents {
		if inc.Status == "resolved" || inc.Status == "suppressed" {
			continue
		}
		sum.OpenIncidents++
		t := inc.CreatedAt
		sev := inc.Severity
		if sev != "critical" && sev != "warning" {
			sev = "warning"
		}
		title := inc.Title
		if inc.Status == "acknowledged" {
			title += " (acknowledged)"
		}
		add(InboxItem{ID: "incident:" + inc.ID, Severity: sev, Category: "alert", Page: "alerts", TargetID: inc.ID, Since: &t,
			Title: title, Detail: inc.Details})
	}

	dbs, _ := s.store.ListDatabases(ctx)
	latest, _ := s.store.LatestDBBackups(ctx)
	sum.DatabasesTotal = len(dbs)
	for _, db := range dbs {
		if db.LastBackupAt != nil && now.Sub(*db.LastBackupAt) <= 36*time.Hour {
			sum.DatabasesBackedUp++
		}
		if !store.BackupSupported(db.Engine) {
			add(InboxItem{ID: "backup:unsupported:" + db.ID, Severity: "info", Category: "backup", Page: "databases", TargetID: db.ID,
				Title: db.Name + " (" + db.Engine + ") is not backed up by Nodos",
				Fix:   "Use the backup tool of your provider for this engine (for MongoDB: mongodump on a cron)."})
			continue
		}
		if strings.TrimSpace(db.BackupCron) == "" {
			add(InboxItem{ID: "backup:noschedule:" + db.ID, Severity: "warning", Category: "backup", Page: "databases", TargetID: db.ID,
				Title: "Automatic backups are off for " + db.Name,
				Fix:   "Open Databases and set a schedule (for example daily at 02:00)."})
			continue
		}
		if _, ok := latest[db.ID]; !ok {
			when := ""
			if t := nextRun(db.BackupCron); t != nil {
				when = " The first one runs " + t.Format("Mon 15:04") + "."
			}
			add(InboxItem{ID: "backup:none:" + db.ID, Severity: "info", Category: "backup", Page: "databases", TargetID: db.ID,
				Title: db.Name + " has never been backed up yet",
				Fix:   "Press Backup now in Databases to make sure it works." + when})
		}
	}
	if since := now.Add(-24 * time.Hour); len(dbs) > 0 {
		for _, db := range dbs {
			bk, _ := s.store.ListDBBackups(ctx, db.ID)
			for _, b := range bk {
				if b.CreatedAt.Before(since) {
					break
				}
				if b.Status == "completed" {
					sum.BackupsOK24h++
				} else {
					sum.BackupsFailed24h++
				}
			}
		}
	}

	projects, _ := s.store.ListProjects(ctx)
	sum.Projects = len(projects)
	unlinked := 0
	for _, c := range containers {
		if c.ProjectID == "" && strings.EqualFold(c.State, "running") {
			unlinked++
		}
	}
	if unlinked > 0 && len(projects) > 0 {
		add(InboxItem{ID: "setup:unlinked-containers", Severity: "info", Category: "setup", Page: "docker",
			Title: fmt.Sprintf("%d running container(s) are not linked to a project", unlinked),
			Fix:   "Open a project, then press \"Match containers\" on its Resources tab, so Nodos can alert you when they stop."})
	}
	for _, p := range projects {
		if strings.TrimSpace(p.AppURL) == "" {
			add(InboxItem{ID: "setup:appurl:" + p.ID, Severity: "info", Category: "setup", Page: "projects", TargetID: p.ID,
				Title: p.Name + " has no public URL",
				Fix:   "Add the App URL in the project settings: Nodos then checks uptime, TLS expiry and health after every deploy."})
		}
		if p.LastAuditAt != nil && p.HealthScore < 70 {
			t := *p.LastAuditAt
			add(InboxItem{ID: "audit:" + p.ID, Severity: "warning", Category: "health", Page: "projects", TargetID: p.ID, Since: &t,
				Title: fmt.Sprintf("%s health score is %d/100", p.Name, p.HealthScore),
				Fix:   "Open the project; every failing check lists its fix."})
		}
		if deps, err := s.store.ListDeployments(ctx, p.ID); err == nil && len(deps) > 0 {
			d := deps[0]
			if d.Status == "failed" || d.Status == "rolled_back" {
				t := d.CreatedAt
				title := "Last deploy of " + p.Name + " failed"
				if d.Status == "rolled_back" {
					title = "Last deploy of " + p.Name + " was rolled back automatically"
				}
				add(InboxItem{ID: "deploy:" + d.ID, Severity: "warning", Category: "deploy", Page: "projects", TargetID: p.ID, Since: &t,
					Title: title, Fix: "Open Projects > Deploy & Rollback to read the log, fix the cause, and deploy again."})
			}
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if sevRank(items[i].Severity) != sevRank(items[j].Severity) {
			return sevRank(items[i].Severity) < sevRank(items[j].Severity)
		}
		ti, tj := items[i].Since, items[j].Since
		if ti != nil && tj != nil {
			return ti.After(*tj)
		}
		return ti != nil && tj == nil
	})
	counts := map[string]int{"critical": 0, "warning": 0, "info": 0}
	visible, hidden := make([]InboxItem, 0, len(items)), []InboxItem{}
	for _, it := range items {
		it.Dismissible = it.Severity != "critical"
		if _, ok := dismissed[inboxKeyPrefix+it.ID]; ok && it.Dismissible {
			hidden = append(hidden, it)
			continue
		}
		counts[it.Severity]++
		visible = append(visible, it)
	}
	return inboxPayload{Items: visible, Counts: counts, Summary: sum, Hidden: hidden}
}

func agentUpdateCommand() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("NODOS_PUBLIC_URL")), "/")
	if base == "" {
		base = "<your Nodos URL>"
	}
	return "curl -sSL " + base + "/install.sh | sudo sh -s -- --update"
}

// ---------- Daily digest ----------

func (s *Server) composeDigest(ctx context.Context, now time.Time) monitor.Message {
	inbox := s.buildInbox(ctx, now)
	sm := inbox.Summary
	need := inbox.Counts["critical"] + inbox.Counts["warning"]
	title := "Daily report: everything looks healthy"
	sev := "info"
	if need > 0 {
		title = fmt.Sprintf("Daily report: %d thing(s) need attention", need)
		sev = "warning"
		if inbox.Counts["critical"] > 0 {
			sev = "critical"
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Servers online: %d/%d · Projects: %d · Open incidents: %d\n", sm.NodesOnline, sm.NodesTotal, sm.Projects, sm.OpenIncidents)
	if sm.DatabasesTotal > 0 {
		fmt.Fprintf(&b, "Backups last 24h: %d ok, %d failed · Databases backed up in 36h: %d/%d\n", sm.BackupsOK24h, sm.BackupsFailed24h, sm.DatabasesBackedUp, sm.DatabasesTotal)
	}
	if ev, err := s.store.ListSecurityEvents(ctx, now.Add(-24*time.Hour), 200); err == nil && len(ev) > 0 {
		fmt.Fprintf(&b, "Security events last 24h: %d\n", len(ev))
	}
	shown := 0
	for _, it := range inbox.Items {
		if it.Severity == "info" {
			continue
		}
		if shown == 8 {
			fmt.Fprintf(&b, "…and %d more in the Inbox.\n", need-shown)
			break
		}
		mark := "!"
		if it.Severity == "critical" {
			mark = "‼"
		}
		fmt.Fprintf(&b, "%s %s\n", mark, it.Title)
		shown++
	}
	if need == 0 && inbox.Counts["info"] > 0 {
		fmt.Fprintf(&b, "%d small suggestion(s) are waiting in the Inbox.\n", inbox.Counts["info"])
	}
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("NODOS_PUBLIC_URL")), "/"); base != "" {
		b.WriteString("Open: " + base + "\n")
	}
	b.WriteString("(You get this every day so you know Nodos itself is still running.)")
	return monitor.Message{Severity: sev, Title: title, Body: b.String()}
}

// maybeSendDigest sends the daily report once per local day at the configured hour.
func (s *Server) maybeSendDigest(ctx context.Context, now time.Time) {
	if !s.store.SettingBool(ctx, setDigestEnabled, defDigestEnabled) || !s.notifier.HasChannel(ctx) {
		return
	}
	local := now.In(time.Local)
	if local.Hour() != clampInt(s.store.SettingInt(ctx, setDigestHour, defDigestHour), 0, 23) {
		return
	}
	if raw := s.store.SettingString(ctx, setDigestLastSent, ""); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			lt := t.In(time.Local)
			if lt.Year() == local.Year() && lt.YearDay() == local.YearDay() {
				return
			}
		}
	}
	if s.notifier.Enqueue(ctx, nil, s.composeDigest(ctx, now)) {
		_ = s.store.SetSetting(ctx, setDigestLastSent, now.UTC().Format(time.RFC3339))
	}
}

func (s *Server) handleDigestNow(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.defaultChannel(r.Context())
	if !ok {
		writeError(w, http.StatusBadRequest, "no notification channel configured yet")
		return
	}
	msg := s.composeDigest(r.Context(), time.Now().UTC())
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.notifier.SendNow(ctx, ch, msg); err != nil {
		writeError(w, http.StatusBadGateway, "sending the report failed: "+err.Error())
		return
	}
	s.audit(r, "settings.digest_now", "settings", ch.Type, msg.Title)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "title": msg.Title, "body": msg.Body})
}
