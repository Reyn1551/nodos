package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/posture"
	"github.com/reynboo/nodos/internal/store"
)

// LiveHub is the part of the WebSocket hub the evaluator needs (an interface so tests can fake it).
type LiveHub interface {
	IsNodeConnected(nodeID string) bool
	BroadcastLive(eventType string, data any)
}

// MetricTypes lists every alert metric the evaluator understands, with a short description of the threshold unit.
var MetricTypes = map[string]string{
	"node_offline":        "VPS agent stopped reporting (threshold unused)",
	"cpu_pct":             "CPU usage percent",
	"mem_pct":             "memory usage percent",
	"disk_pct":            "root disk usage percent",
	"disk_forecast_days":  "days until the root disk is full, from the last 24h trend",
	"endpoint_down":       "monitored URL is down (threshold unused)",
	"ssl_expiry_days":     "days until the TLS certificate of a monitored URL expires",
	"container_unhealthy": "a container linked to a project is stopped, restarting, or unhealthy (threshold unused)",
	"systemd_failed":      "a systemd service is in failed state (threshold unused)",
	"backup_stale":        "hours since the last successful backup of a scheduled database",
	"backup_failed":       "the latest backup attempt of a database failed (threshold unused)",
	"os_updates":          "number of pending OS security updates",
	"host_security":       "number of critical security findings on a server",
	"ssh_failed_logins":   "failed SSH logins on a server in the last 24 hours",
	"endpoint_latency_ms": "response time of a monitored URL in milliseconds",
}

type alertEvalState struct {
	breachSince   map[string]time.Time
	clearSince    map[string]time.Time // when a target became healthy again
	lastNotified  map[string]time.Time
	reminders     map[string]int // notifications sent after the first one
	notifiedTitle map[string]string
}

// maxReminderGap is the longest pause between two reminders about the same open incident.
const maxReminderGap = 24 * time.Hour

type forecastEntry struct {
	at   time.Time
	days float64
	ok   bool
}

// Evaluator turns telemetry into incidents and notifications.
type Evaluator struct {
	st         *store.Store
	hub        LiveHub
	notifier   *Notifier
	openTarget func(string) (string, error)
	log        *slog.Logger
	now        func() time.Time

	state    alertEvalState
	forecast map[string]forecastEntry
	seen     map[string]map[string]bool // rule ID -> targets that still exist this round
}

// NewEvaluator builds an evaluator. openTarget decrypts a rule's stored channel target (nil = plaintext).
func NewEvaluator(st *store.Store, h LiveHub, n *Notifier, openTarget func(string) (string, error), log *slog.Logger) *Evaluator {
	return &Evaluator{
		st:         st,
		hub:        h,
		notifier:   n,
		openTarget: openTarget,
		log:        log,
		now:        func() time.Time { return time.Now().UTC() },
		state: alertEvalState{
			breachSince:   map[string]time.Time{},
			clearSince:    map[string]time.Time{},
			lastNotified:  map[string]time.Time{},
			reminders:     map[string]int{},
			notifiedTitle: map[string]string{},
		},
		forecast: map[string]forecastEntry{},
	}
}

// Run evaluates every 15 seconds until ctx ends.
func (e *Evaluator) Run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.EvaluateOnce(ctx)
		}
	}
}

// EvaluateOnce runs one evaluation pass over every enabled rule.
func (e *Evaluator) EvaluateOnce(ctx context.Context) {
	st := e.st
	nodes, err := st.ListNodes(ctx)
	if err != nil {
		e.log.Warn("alert evaluation skipped: list nodes", "err", err)
		return
	}
	now := e.now()
	offlineNodes := make(map[string]bool)
	nodeNames := make(map[string]string)

	for _, n := range nodes {
		nodeNames[n.ID] = n.Name
		connected := e.hub.IsNodeConnected(n.ID)
		if !connected && (n.LastSeenAt == nil || now.Sub(*n.LastSeenAt) > 35*time.Second) {
			if n.Status != "offline" && n.Status != "pending" {
				_ = st.MarkNodeOffline(ctx, n.ID)
				e.hub.BroadcastLive("node_status", map[string]any{"node_id": n.ID, "status": "offline"})
			}
			offlineNodes[n.ID] = n.LastSeenAt != nil
		}
	}

	// Project -> offline parent node map for root-cause suppression.
	projects, _ := st.ListProjects(ctx)
	projectOfflineParent := make(map[string]string)
	for _, p := range projects {
		if len(p.NodeIDs) == 0 {
			continue
		}
		allOffline := true
		firstOffline := ""
		for _, nid := range p.NodeIDs {
			if offlineNodes[nid] {
				if firstOffline == "" {
					firstOffline = nid
				}
			} else {
				allOffline = false
			}
		}
		if allOffline && firstOffline != "" {
			projectOfflineParent[p.ID] = firstOffline
		}
	}

	rules, err := st.ListAlertRules(ctx)
	if err != nil {
		return
	}
	endpoints, _ := st.ListAPIEndpoints(ctx)
	e.seen = map[string]map[string]bool{}

	var containers []store.ContainerRecord
	var databases []store.DatabaseRecord
	var latestBackups map[string]store.DBBackup
	needs := map[string]bool{}
	for _, r := range rules {
		if r.Enabled {
			needs[r.MetricType] = true
		}
	}
	if needs["container_unhealthy"] || needs["host_security"] {
		containers, _ = st.ListContainers(ctx, "")
	}
	var dismissed map[string]store.Dismissal
	if needs["host_security"] {
		dismissed, _ = st.ActiveDismissals(ctx)
	}
	if needs["backup_stale"] || needs["backup_failed"] {
		databases, _ = st.ListDatabases(ctx)
		latestBackups, _ = st.LatestDBBackups(ctx)
	}

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		e.seen[rule.ID] = map[string]bool{}
		switch rule.MetricType {
		case "node_offline":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				n := n
				e.check(ctx, rule, n.ID, offlineNodes[n.ID], !offlineNodes[n.ID] && n.Status != "offline", func() store.Incident {
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: "critical",
						Title:   fmt.Sprintf("VPS node %s is offline", n.Name),
						Details: "No heartbeat received for more than 35 seconds. Check that the server is up and nodos-agent is running (systemctl status nodos-agent)."}
				})
			}

		case "cpu_pct", "mem_pct", "disk_pct":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				e.markSeen(rule, n.ID)
				if offlineNodes[n.ID] || n.LatestMetrics == nil {
					continue
				}
				val, label, sev, hint := nodeMetric(rule.MetricType, n)
				if math.IsNaN(val) {
					continue
				}
				n := n
				e.check(ctx, rule, n.ID, val >= rule.Threshold, val < rule.Threshold, func() store.Incident {
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: sev,
						Title:   fmt.Sprintf("High %s on %s (%.1f%%)", label, n.Name, val),
						Details: fmt.Sprintf("%s reached %.1f%% (threshold %.1f%%). %s", label, val, rule.Threshold, hint)}
				})
			}

		case "disk_forecast_days":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				e.markSeen(rule, n.ID)
				if offlineNodes[n.ID] {
					continue
				}
				days, ok := e.diskForecast(ctx, n.ID, now)
				if !ok {
					continue
				}
				n := n
				e.check(ctx, rule, n.ID, days <= rule.Threshold, days > rule.Threshold*1.5, func() store.Incident {
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: "warning",
						Title:   fmt.Sprintf("Disk on %s will be full in about %s", n.Name, humanDays(days)),
						Details: "Projected from the last 24 hours of disk usage. Clean old Docker images (docker system prune), rotate logs, or grow the disk."}
				})
			}

		case "endpoint_down":
			for _, ep := range endpoints {
				// A paused check is left unseen, which closes its incident quietly.
				if !ruleTargets(rule, ep.ID) || ep.Paused {
					continue
				}
				e.markSeen(rule, ep.ID)
				if ep.Status == "down" {
					if parentNode := projectOfflineParent[ep.ProjectID]; parentNode != "" {
						// Root-cause suppression: the offline VPS owns the incident.
						_, _, _ = e.st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID: rule.ID, TargetType: "api_endpoint", TargetID: ep.ID, TargetName: ep.Name, Severity: "warning",
							Title:   fmt.Sprintf("API endpoint suppressed: %s", ep.Name),
							Details: fmt.Sprintf("Suppressed because host VPS %s is offline.", nodeNames[parentNode]),
							Status:  "suppressed", SuppressedByNode: parentNode,
						})
						continue
					}
				}
				ep := ep
				e.check(ctx, rule, ep.ID, ep.Status == "down", ep.Status == "healthy" || ep.Status == "degraded", func() store.Incident {
					return store.Incident{TargetType: "api_endpoint", TargetID: ep.ID, TargetName: ep.Name, Severity: "critical",
						Title:   fmt.Sprintf("API endpoint down: %s", ep.Name),
						Details: fmt.Sprintf("%s: %s.", ep.URL, endpointReason(ep))}
				})
			}

		case "endpoint_latency_ms":
			for _, ep := range endpoints {
				if !ruleTargets(rule, ep.ID) || ep.Paused {
					continue
				}
				e.markSeen(rule, ep.ID)
				if ep.Status == "down" || ep.LastCheckedAt == nil {
					continue
				}
				ep := ep
				e.check(ctx, rule, ep.ID, ep.LastLatencyMs >= rule.Threshold, ep.LastLatencyMs < rule.Threshold, func() store.Incident {
					return store.Incident{TargetType: "api_endpoint", TargetID: ep.ID, TargetName: ep.Name, Severity: "warning",
						Title:   fmt.Sprintf("%s is slow (%.0f ms)", ep.Name, ep.LastLatencyMs),
						Details: fmt.Sprintf("%s answered in %.0f ms (threshold %.0f ms). Look for slow queries or a busy server.", ep.URL, ep.LastLatencyMs, rule.Threshold)}
				})
			}

		case "host_security":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				e.markSeen(rule, n.ID)
				if n.Security == nil {
					continue
				}
				var critical []posture.Finding
				for _, f := range NodeFindings(n, containers) {
					if _, accepted := dismissed[FindingKey(n.ID, f.ID)]; f.Severity == "critical" && !accepted {
						critical = append(critical, f)
					}
				}
				n := n
				count := float64(len(critical))
				threshold := math.Max(rule.Threshold, 1)
				e.check(ctx, rule, n.ID, count >= threshold, count < threshold, func() store.Incident {
					var titles []string
					for _, f := range critical {
						titles = append(titles, f.Title)
					}
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: "critical",
						Title:   fmt.Sprintf("%d critical security finding(s) on %s", len(critical), n.Name),
						Details: strings.Join(titles, "; ") + ". Open Security for the fix, or accept the risk there."}
				})
			}

		case "ssh_failed_logins":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				e.markSeen(rule, n.ID)
				if n.Security == nil || !n.Security.SSHLogRead {
					continue
				}
				count := float64(n.Security.FailedLogins)
				n := n
				e.check(ctx, rule, n.ID, count >= rule.Threshold, count < rule.Threshold, func() store.Incident {
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: "warning",
						Title:   fmt.Sprintf("%d failed SSH logins on %s in 24 hours", n.Security.FailedLogins, n.Name),
						Details: "Turn off SSH password login and run fail2ban. Open Security to see where the attempts come from."}
				})
			}

		case "ssl_expiry_days":
			for _, ep := range endpoints {
				if !ruleTargets(rule, ep.ID) {
					continue
				}
				e.markSeen(rule, ep.ID)
				if ep.SSLExpiresAt == nil {
					continue
				}
				days := ep.SSLExpiresAt.Sub(now).Hours() / 24
				ep := ep
				e.check(ctx, rule, ep.ID, days <= rule.Threshold, days > rule.Threshold, func() store.Incident {
					sev := "warning"
					if days <= 3 {
						sev = "critical"
					}
					return store.Incident{TargetType: "api_endpoint", TargetID: ep.ID, TargetName: ep.Name, Severity: sev,
						Title:   fmt.Sprintf("TLS certificate for %s expires in %s", ep.Name, humanDays(days)),
						Details: fmt.Sprintf("Certificate for %s expires on %s. Check that certbot/Caddy/Cloudflare auto-renewal is running.", ep.URL, ep.SSLExpiresAt.Format("2006-01-02"))}
				})
			}

		case "container_unhealthy":
			for _, c := range containers {
				if c.ProjectID == "" {
					continue
				}
				tid := c.NodeID + ":" + c.Name
				if !ruleTargets(rule, tid) && !ruleTargets(rule, c.ProjectID) {
					continue
				}
				e.markSeen(rule, tid)
				if offlineNodes[c.NodeID] {
					continue
				}
				bad, why := containerProblem(c)
				c := c
				e.check(ctx, rule, tid, bad, !bad, func() store.Incident {
					return store.Incident{TargetType: "container", TargetID: tid, TargetName: c.Name, Severity: "critical",
						Title:   fmt.Sprintf("Container %s on %s is %s", c.Name, nodeNames[c.NodeID], why),
						Details: fmt.Sprintf("Image %s, status %q, %d restarts. Open Docker > Logs to see why it stopped.", c.Image, c.Status, c.Restarts)}
				})
			}

		case "systemd_failed":
			for _, n := range nodes {
				if offlineNodes[n.ID] {
					for _, tid := range e.openTargetsWithPrefix(ctx, rule, n.ID+":") {
						e.markSeen(rule, tid)
					}
					continue
				}
				for _, u := range n.SystemdUnits {
					tid := n.ID + ":" + u.Name
					if !ruleTargets(rule, n.ID) && !ruleTargets(rule, tid) {
						continue
					}
					failed := u.ActiveState == "failed"
					if !failed && !e.hasState(rule, tid) {
						continue
					}
					n, u := n, u
					e.check(ctx, rule, tid, failed, !failed, func() store.Incident {
						return store.Incident{TargetType: "systemd_unit", TargetID: tid, TargetName: u.Name, Severity: "critical",
							Title:   fmt.Sprintf("Service %s failed on %s", u.Name, n.Name),
							Details: fmt.Sprintf("systemd reports %s/%s. Run `journalctl -u %s -n 50` or open VPS > Services and cron.", u.ActiveState, u.SubState, u.Name)}
					})
				}
			}

		case "backup_stale":
			for _, db := range databases {
				if strings.TrimSpace(db.BackupCron) == "" || !store.BackupSupported(db.Engine) || !ruleTargets(rule, db.ID) {
					continue
				}
				e.markSeen(rule, db.ID)
				ref := db.CreatedAt
				if db.LastBackupAt != nil {
					ref = *db.LastBackupAt
				}
				hours := now.Sub(ref).Hours()
				db := db
				e.check(ctx, rule, db.ID, hours > rule.Threshold, hours <= rule.Threshold, func() store.Incident {
					last := "never"
					if db.LastBackupAt != nil {
						last = db.LastBackupAt.Format("2006-01-02 15:04 MST")
					}
					return store.Incident{TargetType: "database", TargetID: db.ID, TargetName: db.Name, Severity: "critical",
						Title:   fmt.Sprintf("No successful backup of %s for %.0f hours", db.Name, hours),
						Details: fmt.Sprintf("Last successful backup: %s. Schedule: %s. Check that the VPS agent is online and the dump tool works (Databases > Backup now).", last, db.BackupCron)}
				})
			}

		case "backup_failed":
			for _, db := range databases {
				if !ruleTargets(rule, db.ID) {
					continue
				}
				e.markSeen(rule, db.ID)
				b, ok := latestBackups[db.ID]
				if !ok {
					continue
				}
				failed := b.Status == "failed"
				db := db
				e.check(ctx, rule, db.ID, failed, !failed, func() store.Incident {
					return store.Incident{TargetType: "database", TargetID: db.ID, TargetName: db.Name, Severity: "critical",
						Title:   fmt.Sprintf("Backup of %s failed", db.Name),
						Details: "Error: " + firstLine(b.ErrorMsg, 300)}
				})
			}

		case "os_updates":
			for _, n := range nodes {
				if !ruleTargets(rule, n.ID) {
					continue
				}
				e.markSeen(rule, n.ID)
				if n.Updates == nil || n.Updates.Error != "" || offlineNodes[n.ID] {
					continue
				}
				pending := float64(n.Updates.PendingSecurity)
				threshold := rule.Threshold
				if threshold <= 0 {
					threshold = 1
				}
				n := n
				e.check(ctx, rule, n.ID, pending >= threshold, pending < threshold, func() store.Incident {
					details := fmt.Sprintf("%d security update(s), %d update(s) in total via %s.", n.Updates.PendingSecurity, n.Updates.PendingTotal, n.Updates.Manager)
					if n.Updates.RebootRequired {
						details += " A reboot is also required."
					}
					details += " Open Security to see the packages and install them, or turn on automatic security updates."
					return store.Incident{TargetType: "vps_node", TargetID: n.ID, TargetName: n.Name, Severity: "warning",
						Title:   fmt.Sprintf("%d security update(s) pending on %s", n.Updates.PendingSecurity, n.Name),
						Details: details}
				})
			}
		}
	}

	e.resolveVanished(ctx, rules)
}

func (e *Evaluator) markSeen(rule store.AlertRule, targetID string) {
	if m := e.seen[rule.ID]; m != nil {
		m[targetID] = true
	}
}

func (e *Evaluator) hasState(rule store.AlertRule, targetID string) bool {
	key := rule.ID + ":" + targetID
	_, a := e.state.breachSince[key]
	_, b := e.state.lastNotified[key]
	return a || b
}

func (e *Evaluator) openTargetsWithPrefix(ctx context.Context, rule store.AlertRule, prefix string) []string {
	ids, _ := e.st.OpenIncidentTargets(ctx, rule.ID)
	out := ids[:0]
	for _, id := range ids {
		if strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	return out
}

// check applies anti-flapping duration, cooldown, incident creation, notification, and resolution for one target.
func (e *Evaluator) check(ctx context.Context, rule store.AlertRule, targetID string, breached, healthy bool, build func() store.Incident) {
	e.markSeen(rule, targetID)
	now := e.now()
	key := rule.ID + ":" + targetID
	if breached {
		delete(e.state.clearSince, key)
		if e.st.IsInMaintenance(ctx, targetID) || e.st.IsInMaintenance(ctx, strings.SplitN(targetID, ":", 2)[0]) {
			return
		}
		if !e.state.shouldFire(key, rule.DurationSec, now) {
			return
		}
		inc := build()
		inc.RuleID = rule.ID
		inc.TargetID = targetID
		saved, created, err := e.st.CreateOrGetOpenIncident(ctx, inc)
		if err != nil {
			e.log.Warn("create incident failed", "err", err, "rule", rule.Name)
			return
		}
		// Acknowledged incidents stay quiet until they resolve; suppressed ones belong to their root cause.
		if !created && (saved.Status == "acknowledged" || saved.Status == "suppressed") {
			return
		}
		if created || e.state.cooldownReady(key, rule.CooldownSec, now) {
			e.hub.BroadcastLive("incident_opened", saved)
			title := saved.Title
			if _, reminded := e.state.lastNotified[key]; reminded && !created {
				title = fmt.Sprintf("Still open after %s: %s", humanSpan(now.Sub(saved.CreatedAt)), title)
				e.state.reminders[key]++
			}
			e.notifyRule(ctx, rule, Message{Severity: saved.Severity, Title: title, Body: saved.Details, IncidentID: saved.ID, Target: saved.TargetName})
			e.state.lastNotified[key] = now
			e.state.notifiedTitle[key] = saved.Title
		}
		return
	}
	delete(e.state.breachSince, key)
	if !healthy {
		delete(e.state.clearSince, key)
		return
	}
	// Recovery has to last as long as the problem had to, or a value around the limit opens and closes all day.
	if e.state.recovered(key, rule.DurationSec, now) {
		e.resolve(ctx, rule, targetID)
	}
}

func (e *Evaluator) resolve(ctx context.Context, rule store.AlertRule, targetID string) {
	key := rule.ID + ":" + targetID
	_ = e.st.ResolveIncidentsByRuleTarget(ctx, rule.ID, targetID)
	if title, ok := e.state.notifiedTitle[key]; ok {
		e.notifyRule(ctx, rule, Message{Severity: "info", Title: "Resolved: " + title, Body: "The condition is back to normal."})
		delete(e.state.notifiedTitle, key)
	}
	delete(e.state.lastNotified, key)
	delete(e.state.reminders, key)
}

// resolveVanished closes incidents whose target no longer exists (deleted node, removed container, ...).
func (e *Evaluator) resolveVanished(ctx context.Context, rules []store.AlertRule) {
	for _, rule := range rules {
		seen, evaluated := e.seen[rule.ID]
		if !evaluated {
			continue
		}
		targets, err := e.st.OpenIncidentTargets(ctx, rule.ID)
		if err != nil {
			continue
		}
		for _, tid := range targets {
			if !seen[tid] {
				key := rule.ID + ":" + tid
				_ = e.st.ResolveIncidentsByRuleTarget(ctx, rule.ID, tid)
				delete(e.state.breachSince, key)
				delete(e.state.clearSince, key)
				delete(e.state.lastNotified, key)
				delete(e.state.reminders, key)
				delete(e.state.notifiedTitle, key)
			}
		}
	}
}

func (e *Evaluator) notifyRule(ctx context.Context, rule store.AlertRule, msg Message) {
	if e.notifier == nil {
		return
	}
	var ch *Channel
	if raw := strings.TrimSpace(rule.ChannelTarget); raw != "" {
		plain := raw
		if e.openTarget != nil {
			p, err := e.openTarget(raw)
			if err != nil {
				e.log.Warn("cannot decrypt alert rule channel, using default channel", "rule", rule.Name, "err", err)
				plain = ""
			} else {
				plain = p
			}
		}
		if plain != "" {
			ch = &Channel{Type: rule.ChannelType, Target: plain}
		}
	}
	e.notifier.Enqueue(ctx, ch, msg)
}

// diskForecast returns days until the root disk is full, cached for 10 minutes per node.
func (e *Evaluator) diskForecast(ctx context.Context, nodeID string, now time.Time) (float64, bool) {
	if c, ok := e.forecast[nodeID]; ok && now.Sub(c.at) < 10*time.Minute {
		return c.days, c.ok
	}
	ts, vals, err := e.st.NodeDiskSamples(ctx, nodeID, now.Add(-24*time.Hour))
	entry := forecastEntry{at: now}
	if err == nil {
		pts := make([]SamplePoint, 0, len(ts))
		for i := range ts {
			if vals[i] > 0 {
				pts = append(pts, SamplePoint{Time: ts[i], Value: vals[i]})
			}
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].Time.Before(pts[j].Time) })
		entry.days, entry.ok = ForecastDaysUntil(pts, 100, 30, 6*time.Hour)
	}
	e.forecast[nodeID] = entry
	return entry.days, entry.ok
}

// DiskForecast exposes the cached forecast for the inbox (ok=false when not enough data).
func (e *Evaluator) DiskForecast(ctx context.Context, nodeID string) (float64, bool) {
	return e.diskForecast(ctx, nodeID, e.now())
}

func ruleTargets(rule store.AlertRule, id string) bool {
	t := strings.TrimSpace(rule.TargetID)
	return t == "" || t == "*" || t == id
}

func nodeMetric(metric string, n store.VPSNode) (val float64, label, severity, hint string) {
	m := n.LatestMetrics
	switch metric {
	case "cpu_pct":
		return m.CPUPct, "CPU", "warning", "Open VPS > Processes to see what is using it."
	case "mem_pct":
		if m.MemTotalBytes == 0 {
			return math.NaN(), "", "", ""
		}
		return float64(m.MemUsedBytes) / float64(m.MemTotalBytes) * 100, "memory", "warning", "Set memory limits on containers so one leak cannot freeze the server."
	default:
		return m.DiskUsedPct, "disk usage", "critical", "Clean old Docker images (docker system prune), logs, or backups."
	}
}

func endpointReason(ep store.APIEndpoint) string {
	switch {
	case ep.LastError != "":
		return ep.LastError
	case ep.LastStatusCode > 0:
		return fmt.Sprintf("returned HTTP %d", ep.LastStatusCode)
	}
	return "no answer"
}

// FindingKey is the dismissal key of a security finding on a node.
func FindingKey(nodeID, findingID string) string { return "finding:" + nodeID + ":" + findingID }

// NodeFindings returns every security finding of a node and the containers on it, worst first.
func NodeFindings(n store.VPSNode, containers []store.ContainerRecord) []posture.Finding {
	published := map[int]bool{} // reported per container, so the host check skips them
	var out []posture.Finding
	for _, c := range containers {
		if c.NodeID != n.ID || c.Security == nil {
			continue
		}
		for _, p := range c.Security.PublicPorts {
			published[p] = true
		}
		out = append(out, posture.Container(c.Name, c.Security)...)
	}
	out = append(posture.Host(n.Security, published), out...)
	sort.SliceStable(out, func(i, j int) bool { return posture.Rank(out[i].Severity) > posture.Rank(out[j].Severity) })
	return out
}

func containerProblem(c store.ContainerRecord) (bool, string) {
	state := strings.ToLower(c.State)
	status := strings.ToLower(c.Status)
	switch {
	case state == "restarting":
		return true, "restarting in a loop"
	case strings.Contains(status, "(unhealthy)"):
		return true, "unhealthy"
	case state != "running" && c.Security != nil && c.Security.OOMKilled:
		return true, "stopped because it ran out of memory"
	case state != "running":
		return true, "stopped (" + c.State + ")"
	}
	return false, ""
}

func humanDays(days float64) string {
	switch {
	case days < 0:
		return "0 days (already passed)"
	case days < 1:
		return fmt.Sprintf("%.0f hours", math.Max(1, days*24))
	case days < 1.5:
		return "1 day"
	default:
		return fmt.Sprintf("%.0f days", days)
	}
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	if s == "" {
		return "unknown error"
	}
	return s
}

func (s *alertEvalState) shouldFire(key string, durationSec int, now time.Time) bool {
	if durationSec <= 0 {
		return true
	}
	first, ok := s.breachSince[key]
	if !ok {
		s.breachSince[key] = now
		return false
	}
	return now.Sub(first) >= time.Duration(durationSec)*time.Second
}

// recovered reports whether a target has been healthy for durationSec.
func (s *alertEvalState) recovered(key string, durationSec int, now time.Time) bool {
	since, ok := s.clearSince[key]
	if !ok {
		s.clearSince[key] = now
		since = now
	}
	return now.Sub(since) >= time.Duration(durationSec)*time.Second
}

// cooldownReady reports whether a reminder is due. The pause doubles with each reminder up to a day, so an
// outage that lasts for days does not bury other messages.
func (s *alertEvalState) cooldownReady(key string, cooldownSec int, now time.Time) bool {
	last, ok := s.lastNotified[key]
	if !ok {
		return true
	}
	return now.Sub(last) >= reminderGap(cooldownSec, s.reminders[key])
}

func reminderGap(cooldownSec, sent int) time.Duration {
	if cooldownSec <= 0 {
		cooldownSec = 300
	}
	gap := time.Duration(cooldownSec) * time.Second
	for range sent {
		if gap >= maxReminderGap {
			break
		}
		gap = min(gap*2, maxReminderGap)
	}
	return gap
}

func humanSpan(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "1 minute"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}
