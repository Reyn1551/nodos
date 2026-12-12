package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/hub"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

type alertEvalState struct {
	breachSince  map[string]time.Time
	lastNotified map[string]time.Time
}

// StartAlertEvaluator checks node health, thresholds with anti-flapping duration, cooldowns, and root-cause suppression.
func StartAlertEvaluator(ctx context.Context, st *store.Store, h *hub.Hub, log *slog.Logger) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	state := &alertEvalState{
		breachSince:  make(map[string]time.Time),
		lastNotified: make(map[string]time.Time),
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			evaluateOnce(ctx, st, h, state, log)
		}
	}
}

func evaluateOnce(ctx context.Context, st *store.Store, h *hub.Hub, state *alertEvalState, log *slog.Logger) {
	nodes, err := st.ListNodes(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	offlineNodes := make(map[string]bool)

	for _, n := range nodes {
		if n.LastSeenAt != nil && now.Sub(*n.LastSeenAt) > 35*time.Second && !h.IsNodeConnected(n.ID) {
			if n.Status != "offline" {
				_ = st.MarkNodeOffline(ctx, n.ID)
				h.BroadcastLive("node_status", map[string]any{"node_id": n.ID, "status": "offline"})
			}
			offlineNodes[n.ID] = true
		} else if h.IsNodeConnected(n.ID) {
			offlineNodes[n.ID] = false
		}
	}

	// Build project -> offline parent node map for root-cause suppression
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

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		switch rule.MetricType {
		case "node_offline":
			for _, n := range nodes {
				if rule.TargetID != "*" && rule.TargetID != n.ID {
					continue
				}
				key := rule.ID + ":" + n.ID
				if offlineNodes[n.ID] && !st.IsInMaintenance(ctx, n.ID) {
					if state.shouldFire(key, rule.DurationSec, now) {
						inc, created, _ := st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID:     rule.ID,
							TargetType: "vps_node",
							TargetID:   n.ID,
							TargetName: n.Name,
							Severity:   "critical",
							Title:      fmt.Sprintf("VPS node %s is offline", n.Name),
							Details:    "No heartbeat received for more than 35 seconds.",
						})
						if created || state.cooldownReady(key, rule.CooldownSec, now) {
							h.BroadcastLive("incident_opened", inc)
							dispatchNotification(ctx, rule, inc, log)
							state.lastNotified[key] = now
						}
					}
				} else if !offlineNodes[n.ID] && n.Status == "online" {
					delete(state.breachSince, key)
					_ = st.ResolveIncidentsByRuleTarget(ctx, rule.ID, n.ID)
				}
			}

		case "cpu_pct":
			for _, n := range nodes {
				if rule.TargetID != "*" && rule.TargetID != n.ID {
					continue
				}
				if offlineNodes[n.ID] || n.LatestMetrics == nil {
					continue
				}
				key := rule.ID + ":" + n.ID
				if n.LatestMetrics.CPUPct >= rule.Threshold && !st.IsInMaintenance(ctx, n.ID) {
					if state.shouldFire(key, rule.DurationSec, now) {
						inc, created, _ := st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID:     rule.ID,
							TargetType: "vps_node",
							TargetID:   n.ID,
							TargetName: n.Name,
							Severity:   "warning",
							Title:      fmt.Sprintf("High CPU on %s (%.1f%%)", n.Name, n.LatestMetrics.CPUPct),
							Details:    fmt.Sprintf("CPU utilization reached %.1f%% (threshold %.1f%%).", n.LatestMetrics.CPUPct, rule.Threshold),
						})
						if created || state.cooldownReady(key, rule.CooldownSec, now) {
							h.BroadcastLive("incident_opened", inc)
							dispatchNotification(ctx, rule, inc, log)
							state.lastNotified[key] = now
						}
					}
				} else if n.LatestMetrics.CPUPct < rule.Threshold {
					delete(state.breachSince, key)
					_ = st.ResolveIncidentsByRuleTarget(ctx, rule.ID, n.ID)
				}
			}

		case "disk_pct":
			for _, n := range nodes {
				if rule.TargetID != "*" && rule.TargetID != n.ID {
					continue
				}
				if offlineNodes[n.ID] || n.LatestMetrics == nil {
					continue
				}
				key := rule.ID + ":" + n.ID
				if n.LatestMetrics.DiskUsedPct >= rule.Threshold && !st.IsInMaintenance(ctx, n.ID) {
					if state.shouldFire(key, rule.DurationSec, now) {
						inc, created, _ := st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID:     rule.ID,
							TargetType: "vps_node",
							TargetID:   n.ID,
							TargetName: n.Name,
							Severity:   "critical",
							Title:      fmt.Sprintf("Disk usage critical on %s (%.1f%%)", n.Name, n.LatestMetrics.DiskUsedPct),
							Details:    fmt.Sprintf("Root disk reached %.1f%% capacity.", n.LatestMetrics.DiskUsedPct),
						})
						if created || state.cooldownReady(key, rule.CooldownSec, now) {
							h.BroadcastLive("incident_opened", inc)
							dispatchNotification(ctx, rule, inc, log)
							state.lastNotified[key] = now
						}
					}
				} else if n.LatestMetrics.DiskUsedPct < rule.Threshold {
					delete(state.breachSince, key)
					_ = st.ResolveIncidentsByRuleTarget(ctx, rule.ID, n.ID)
				}
			}

		case "endpoint_down":
			for _, ep := range endpoints {
				if rule.TargetID != "*" && rule.TargetID != ep.ID {
					continue
				}
				key := rule.ID + ":" + ep.ID
				if ep.Status == "down" && !st.IsInMaintenance(ctx, ep.ID) {
					if parentNode := projectOfflineParent[ep.ProjectID]; parentNode != "" {
						// Root-cause suppression: parent VPS offline owns the incident, suppress alert storm.
						_, _, _ = st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID:           rule.ID,
							TargetType:       "api_endpoint",
							TargetID:         ep.ID,
							TargetName:       ep.Name,
							Severity:         "warning",
							Title:            fmt.Sprintf("API endpoint suppressed: %s", ep.Name),
							Details:          fmt.Sprintf("Suppressed because host VPS %s is offline.", parentNode),
							Status:           "suppressed",
							SuppressedByNode: parentNode,
						})
						continue
					}
					if state.shouldFire(key, rule.DurationSec, now) {
						inc, created, _ := st.CreateOrGetOpenIncident(ctx, store.Incident{
							RuleID:     rule.ID,
							TargetType: "api_endpoint",
							TargetID:   ep.ID,
							TargetName: ep.Name,
							Severity:   "critical",
							Title:      fmt.Sprintf("API endpoint down: %s", ep.Name),
							Details:    fmt.Sprintf("URL %s returned HTTP %d.", ep.URL, ep.LastStatusCode),
						})
						if created || state.cooldownReady(key, rule.CooldownSec, now) {
							h.BroadcastLive("incident_opened", inc)
							dispatchNotification(ctx, rule, inc, log)
							state.lastNotified[key] = now
						}
					}
				} else if ep.Status == "healthy" {
					delete(state.breachSince, key)
					_ = st.ResolveIncidentsByRuleTarget(ctx, rule.ID, ep.ID)
				}
			}
		}
	}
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

func (s *alertEvalState) cooldownReady(key string, cooldownSec int, now time.Time) bool {
	if cooldownSec <= 0 {
		cooldownSec = 300
	}
	last, ok := s.lastNotified[key]
	if !ok {
		return true
	}
	return now.Sub(last) >= time.Duration(cooldownSec)*time.Second
}

func dispatchNotification(ctx context.Context, rule store.AlertRule, inc *store.Incident, log *slog.Logger) {
	target := strings.TrimSpace(rule.ChannelTarget)
	if target == "" {
		return
	}

	msg := fmt.Sprintf("[Nodos %s] %s\n%s", strings.ToUpper(inc.Severity), inc.Title, inc.Details)
	var body []byte
	targetURL := target

	switch strings.ToLower(rule.ChannelType) {
	case "discord":
		body, _ = json.Marshal(map[string]string{"content": msg})
	case "telegram":
		if parts := strings.SplitN(target, "|", 2); len(parts) == 2 {
			targetURL = fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", parts[0])
			body, _ = json.Marshal(map[string]string{"chat_id": parts[1], "text": msg})
		} else {
			body, _ = json.Marshal(map[string]string{"text": msg})
		}
	default:
		body, _ = json.Marshal(map[string]any{
			"incident_id": inc.ID,
			"severity":    inc.Severity,
			"title":       inc.Title,
			"details":     inc.Details,
			"target":      inc.TargetName,
			"created_at":  inc.CreatedAt,
		})
	}

	allowPrivate := security.AllowPrivateTargets()
	if _, err := security.ValidateHTTPURL(targetURL, allowPrivate); err != nil {
		log.Warn("blocked alert notification target by SSRF policy", "err", err)
		return
	}

	client := security.NewSafeHTTPClient(6*time.Second, allowPrivate)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Warn("alert webhook failed", "err", err, "channel", rule.ChannelType)
		return
	}
	_ = resp.Body.Close()
}
