package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/protocol"
)

func (s *Store) GetNode(ctx context.Context, id string) (*VPSNode, error) {
	var n VPSNode
	var specRaw, metricsRaw, procRaw, sysRaw, cronRaw, updRaw, secRaw string
	var lastSeen sql.NullTime

	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, hostname, agent_version, spec_json, status, docker_status, systemd_status,
		        latest_metrics_json, processes_json, systemd_json, cron_json, updates_json, security_json, last_seen_at, created_at,
		        (SELECT COUNT(*) FROM containers c WHERE c.node_id = vps_nodes.id)
		 FROM vps_nodes WHERE id = ?`, id,
	).Scan(&n.ID, &n.Name, &n.Hostname, &n.AgentVersion, &specRaw, &n.Status, &n.DockerStatus, &n.SystemdStatus,
		&metricsRaw, &procRaw, &sysRaw, &cronRaw, &updRaw, &secRaw, &lastSeen, &n.CreatedAt, &n.ContainersCnt)
	if err != nil {
		return nil, err
	}
	if lastSeen.Valid {
		t := lastSeen.Time
		n.LastSeenAt = &t
	}
	_ = json.Unmarshal([]byte(specRaw), &n.Spec)
	if metricsRaw != "" && metricsRaw != "{}" {
		var hm protocol.HostMetrics
		if json.Unmarshal([]byte(metricsRaw), &hm) == nil {
			n.LatestMetrics = &hm
		}
	}
	_ = json.Unmarshal([]byte(procRaw), &n.Processes)
	_ = json.Unmarshal([]byte(sysRaw), &n.SystemdUnits)
	_ = json.Unmarshal([]byte(cronRaw), &n.CronJobs)
	n.Updates = decodeUpdates(updRaw)
	n.Security = decodeHostSecurity(secRaw)
	return &n, nil
}

func (s *Store) ListNodes(ctx context.Context) ([]VPSNode, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, hostname, agent_version, spec_json, status, docker_status, systemd_status,
		        latest_metrics_json, systemd_json, updates_json, security_json, last_seen_at, created_at,
		        (SELECT COUNT(*) FROM containers c WHERE c.node_id = vps_nodes.id)
		 FROM vps_nodes ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]VPSNode, 0)
	for rows.Next() {
		var n VPSNode
		var specRaw, metricsRaw, sysRaw, updRaw, secRaw string
		var lastSeen sql.NullTime
		if err := rows.Scan(&n.ID, &n.Name, &n.Hostname, &n.AgentVersion, &specRaw, &n.Status, &n.DockerStatus, &n.SystemdStatus,
			&metricsRaw, &sysRaw, &updRaw, &secRaw, &lastSeen, &n.CreatedAt, &n.ContainersCnt); err != nil {
			return nil, err
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			n.LastSeenAt = &t
		}
		_ = json.Unmarshal([]byte(specRaw), &n.Spec)
		if metricsRaw != "" && metricsRaw != "{}" {
			var hm protocol.HostMetrics
			if json.Unmarshal([]byte(metricsRaw), &hm) == nil {
				n.LatestMetrics = &hm
			}
		}
		_ = json.Unmarshal([]byte(sysRaw), &n.SystemdUnits)
		n.Updates = decodeUpdates(updRaw)
		n.Security = decodeHostSecurity(secRaw)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) DeleteNode(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vps_nodes WHERE id = ?`, id)
	return err
}

func (s *Store) MarkNodeOffline(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vps_nodes SET status = 'offline' WHERE id = ?`, id)
	return err
}

func (s *Store) UpdateHeartbeat(ctx context.Context, nodeID string, hb protocol.HeartbeatPayload) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`UPDATE vps_nodes SET hostname = ?, agent_version = ?, spec_json = ?, docker_status = ?, systemd_status = ?, status = 'online', last_seen_at = ? WHERE id = ?`,
		hb.Hostname, hb.AgentVersion, mustJSON(hb.Spec), hb.DockerStatus, hb.SystemdStatus, now, nodeID,
	)
	return err
}

func (s *Store) SaveMetricsBatch(ctx context.Context, nodeID string, batch protocol.MetricsBatchPayload) error {
	now := time.Now().UTC()
	if batch.Host.Time.IsZero() {
		batch.Host.Time = now
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	setClauses := []string{"status = 'online'", "latest_metrics_json = ?", "last_seen_at = ?"}
	args := []any{mustJSON(batch.Host), now}
	if batch.Processes != nil {
		setClauses = append(setClauses, "processes_json = ?")
		args = append(args, mustJSON(batch.Processes))
	}
	if batch.Systemd != nil {
		setClauses = append(setClauses, "systemd_json = ?")
		args = append(args, mustJSON(batch.Systemd))
	}
	if batch.CronJobs != nil {
		setClauses = append(setClauses, "cron_json = ?")
		args = append(args, mustJSON(batch.CronJobs))
	}
	if batch.Updates != nil {
		setClauses = append(setClauses, "updates_json = ?")
		args = append(args, mustJSON(batch.Updates))
	}
	args = append(args, nodeID)
	updateQuery := "UPDATE vps_nodes SET " + strings.Join(setClauses, ", ") + " WHERE id = ?"
	if _, err := tx.ExecContext(ctx, updateQuery, args...); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO node_metrics (node_id, time, cpu_pct, mem_used_bytes, mem_total_bytes, disk_used_pct, net_rx_bps, net_tx_bps, load_1m) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nodeID, batch.Host.Time, batch.Host.CPUPct, batch.Host.MemUsedBytes, batch.Host.MemTotalBytes, batch.Host.DiskUsedPct, batch.Host.NetRxBps, batch.Host.NetTxBps, batch.Host.Load1m,
	); err != nil {
		return err
	}

	if batch.Containers != nil {
		// Build project matching index from registered projects' containers list and slugs.
		projectMap := map[string]string{}
		slugMap := map[string]string{}
		idSet := map[string]bool{}
		pRows, err := tx.QueryContext(ctx, `SELECT id, slug, containers_json FROM projects`)
		if err == nil {
			for pRows.Next() {
				var pid, slug, cJSON string
				if pRows.Scan(&pid, &slug, &cJSON) == nil {
					idSet[pid] = true
					if sKey := strings.ToLower(strings.TrimSpace(slug)); sKey != "" {
						slugMap[sKey] = pid
					}
					var names []string
					_ = json.Unmarshal([]byte(cJSON), &names)
					for _, cname := range names {
						clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cname), "/"))
						if clean != "" {
							projectMap[clean] = pid
						}
					}
				}
			}
			pRows.Close()
		}

		// Replace snapshot containers for this node cleanly.
		if _, err := tx.ExecContext(ctx, `DELETE FROM containers WHERE node_id = ?`, nodeID); err != nil {
			return err
		}
		for _, c := range batch.Containers {
			cleanName := strings.TrimPrefix(c.Name, "/")
			pid := projectMap[strings.ToLower(cleanName)]
			if pid == "" && c.Labels != nil {
				if rawProj := strings.TrimSpace(c.Labels["nodos.project"]); rawProj != "" {
					if idSet[rawProj] {
						pid = rawProj
					} else if matched, ok := slugMap[strings.ToLower(rawProj)]; ok {
						pid = matched
					}
				}
			}
			if pid == "" && c.Labels != nil {
				if composeProj := strings.TrimSpace(c.Labels["com.docker.compose.project"]); composeProj != "" {
					if matched, ok := slugMap[strings.ToLower(composeProj)]; ok {
						pid = matched
					}
				}
			}
			_, err := tx.ExecContext(ctx,
				`INSERT INTO containers (id, node_id, container_id, name, image, state, status, ports, cpu_pct, mem_used_mb, mem_limit_mb, net_rx_bps, net_tx_bps, restarts, project_id, security_json, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				uuid.NewString(), nodeID, c.ID, cleanName, c.Image, c.State, c.Status, c.Ports, c.CPUPct, c.MemUsedMB, c.MemLimit, c.NetRxBps, c.NetTxBps, c.Restarts, pid, encodeContainerSecurity(c.Security), now,
			)
			if err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

func encodeContainerSecurity(cs *protocol.ContainerSecurity) string {
	if cs == nil {
		return ""
	}
	return mustJSON(cs)
}

// GetNodeMetrics returns the whole period since the given time in at most maxPoints averaged buckets,
// oldest first. CPUMaxPct keeps the peak of each bucket, so short spikes stay visible on long ranges.
func (s *Store) GetNodeMetrics(ctx context.Context, nodeID string, since time.Time, maxPoints int) ([]NodeMetricPoint, error) {
	if maxPoints <= 0 || maxPoints > 1000 {
		maxPoints = 240
	}
	since = since.UTC()
	width := time.Since(since)/time.Duration(maxPoints) + 1
	rows, err := s.db.QueryContext(ctx,
		`SELECT time, cpu_pct, mem_used_bytes, mem_total_bytes, disk_used_pct, net_rx_bps, net_tx_bps, load_1m
		 FROM node_metrics WHERE node_id = ? AND time >= ? ORDER BY time ASC`,
		nodeID, since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NodeMetricPoint, 0, maxPoints)
	var sum NodeMetricPoint
	var memSum float64
	count, current := 0, int64(-1)
	flush := func() {
		if count == 0 {
			return
		}
		n := float64(count)
		sum.CPUPct /= n
		sum.DiskUsedPct /= n
		sum.NetRxBps /= n
		sum.NetTxBps /= n
		sum.Load1m /= n
		sum.MemUsedBytes = uint64(memSum / n)
		out = append(out, sum)
	}
	for rows.Next() {
		var pt NodeMetricPoint
		if err := rows.Scan(&pt.Time, &pt.CPUPct, &pt.MemUsedBytes, &pt.MemTotal, &pt.DiskUsedPct, &pt.NetRxBps, &pt.NetTxBps, &pt.Load1m); err != nil {
			return nil, err
		}
		if b := int64(pt.Time.Sub(since) / width); b != current {
			flush()
			current, count, memSum = b, 0, 0
			sum = NodeMetricPoint{NodeID: nodeID}
		}
		count++
		sum.Time, sum.MemTotal = pt.Time, pt.MemTotal
		sum.CPUPct += pt.CPUPct
		sum.DiskUsedPct += pt.DiskUsedPct
		sum.NetRxBps += pt.NetRxBps
		sum.NetTxBps += pt.NetTxBps
		sum.Load1m += pt.Load1m
		memSum += float64(pt.MemUsedBytes)
		sum.CPUMaxPct = max(sum.CPUMaxPct, pt.CPUPct)
	}
	flush()
	return out, rows.Err()
}

func (s *Store) ListContainers(ctx context.Context, nodeID string) ([]ContainerRecord, error) {
	q := `SELECT c.id, c.node_id, COALESCE(n.name, ''), c.container_id, c.name, c.image, c.state, c.status, c.ports,
	             c.cpu_pct, c.mem_used_mb, c.mem_limit_mb, c.net_rx_bps, c.net_tx_bps, c.restarts, c.project_id, c.security_json, c.updated_at
	      FROM containers c LEFT JOIN vps_nodes n ON n.id = c.node_id`
	var rows *sql.Rows
	var err error
	if nodeID != "" {
		rows, err = s.db.QueryContext(ctx, q+` WHERE c.node_id = ? ORDER BY c.name ASC`, nodeID)
	} else {
		rows, err = s.db.QueryContext(ctx, q+` ORDER BY c.updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerRecord, 0)
	for rows.Next() {
		var c ContainerRecord
		var secRaw string
		if err := rows.Scan(&c.ID, &c.NodeID, &c.NodeName, &c.ContainerID, &c.Name, &c.Image, &c.State, &c.Status, &c.Ports,
			&c.CPUPct, &c.MemUsedMB, &c.MemLimitMB, &c.NetRxBps, &c.NetTxBps, &c.Restarts, &c.ProjectID, &secRaw, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if secRaw != "" {
			var cs protocol.ContainerSecurity
			if json.Unmarshal([]byte(secRaw), &cs) == nil {
				c.Security = &cs
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type CreateProjectInput struct {
	Slug         string
	Name         string
	Owner        string
	RepoURL      string
	Branch       string
	Environment  string
	ProjectType  string
	NodeIDs      []string
	Containers   []string
	SystemdUnits []string
	ComposePath  string
	AppURL       string
}

func (s *Store) CreateProject(ctx context.Context, in CreateProjectInput) (*Project, string, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, "", errors.New("project name is required")
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		slug = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(in.Name), " ", "-"))
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if in.Branch == "" {
		in.Branch = "main"
	}
	if in.Owner == "" {
		in.Owner = "owner"
	}
	projectType := normalizeProjectType(in.ProjectType)
	rawKey, err := crypto.GenerateToken("ndk_live_", 20)
	if err != nil {
		return nil, "", err
	}
	prefix := rawKey[:16] + "..."
	id := "prj_" + uuid.NewString()[:10]
	now := time.Now().UTC()

	manifest := protocol.NodosManifest{
		Schema: "https://nodos.domain/schemas/nodos.v1.json",
		Project: protocol.ManifestProject{
			ID:         id,
			Name:       in.Name,
			Owner:      in.Owner,
			Repository: in.RepoURL,
		},
		Environments: map[string]protocol.ManifestEnvEntry{
			in.Environment: {
				VPSNodes:     in.NodeIDs,
				Runtime:      "docker-compose",
				ComposePath:  in.ComposePath,
				Containers:   in.Containers,
				SystemdUnits: in.SystemdUnits,
			},
		},
	}

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO projects (id, slug, name, owner, repo_url, branch, active_commit, environment, project_type, node_ids_json, containers_json, systemd_units_json, compose_path, app_url, manifest_json, ingest_key_hash, ingest_key_prefix, compliance_status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'Stale', ?)`,
		id, slug, in.Name, in.Owner, in.RepoURL, in.Branch, "init", in.Environment, projectType,
		mustJSON(in.NodeIDs), mustJSON(in.Containers), mustJSON(in.SystemdUnits), in.ComposePath, in.AppURL,
		mustJSON(manifest), crypto.HashToken(rawKey), prefix, now,
	)
	if err != nil {
		return nil, "", err
	}
	p, err := s.GetProject(ctx, id)
	return p, rawKey, err
}

func (s *Store) GetProject(ctx context.Context, id string) (*Project, error) {
	var p Project
	var nodeJSON, contJSON, sysJSON, manJSON string
	var lastHB, lastAudit sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT id, slug, name, owner, repo_url, branch, active_commit, environment, project_type, node_ids_json, containers_json, systemd_units_json, compose_path, app_url, health_score, last_audit_json, last_audit_at, manifest_json, ingest_key_prefix, compliance_status, last_heartbeat_at, created_at
		 FROM projects WHERE id = ? OR slug = ?`, id, id,
	).Scan(&p.ID, &p.Slug, &p.Name, &p.Owner, &p.RepoURL, &p.Branch, &p.ActiveCommit, &p.Environment, &p.ProjectType, &nodeJSON, &contJSON, &sysJSON, &p.ComposePath, &p.AppURL, &p.HealthScore, &p.LastAuditJSON, &lastAudit, &manJSON, &p.IngestKeyPrefix, &p.ComplianceStatus, &lastHB, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	p.ProjectType = normalizeProjectType(p.ProjectType)
	if lastHB.Valid {
		t := lastHB.Time
		p.LastHeartbeatAt = &t
	}
	if lastAudit.Valid {
		t := lastAudit.Time
		p.LastAuditAt = &t
	}
	_ = json.Unmarshal([]byte(nodeJSON), &p.NodeIDs)
	_ = json.Unmarshal([]byte(contJSON), &p.Containers)
	_ = json.Unmarshal([]byte(sysJSON), &p.SystemdUnits)
	if manJSON != "" && manJSON != "{}" {
		var m protocol.NodosManifest
		if json.Unmarshal([]byte(manJSON), &m) == nil {
			p.Manifest = &m
		}
	}
	return &p, nil
}

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, slug, name, owner, repo_url, branch, active_commit, environment, project_type, node_ids_json, containers_json, systemd_units_json, compose_path, app_url, health_score, last_audit_at, manifest_json, ingest_key_prefix, compliance_status, last_heartbeat_at, created_at
		 FROM projects ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Project, 0)
	for rows.Next() {
		var p Project
		var nodeJSON, contJSON, sysJSON, manJSON string
		var lastHB, lastAudit sql.NullTime
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Owner, &p.RepoURL, &p.Branch, &p.ActiveCommit, &p.Environment, &p.ProjectType, &nodeJSON, &contJSON, &sysJSON, &p.ComposePath, &p.AppURL, &p.HealthScore, &lastAudit, &manJSON, &p.IngestKeyPrefix, &p.ComplianceStatus, &lastHB, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.ProjectType = normalizeProjectType(p.ProjectType)
		if lastHB.Valid {
			t := lastHB.Time
			p.LastHeartbeatAt = &t
		}
		if lastAudit.Valid {
			t := lastAudit.Time
			p.LastAuditAt = &t
		}
		_ = json.Unmarshal([]byte(nodeJSON), &p.NodeIDs)
		_ = json.Unmarshal([]byte(contJSON), &p.Containers)
		_ = json.Unmarshal([]byte(sysJSON), &p.SystemdUnits)
		if manJSON != "" && manJSON != "{}" {
			var m protocol.NodosManifest
			if json.Unmarshal([]byte(manJSON), &m) == nil {
				p.Manifest = &m
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func normalizeProjectType(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "static") {
		return "static"
	}
	return "vps"
}

func (s *Store) UpdateProjectSettings(ctx context.Context, id, name, projectType, appURL, composePath, repoURL string, nodeIDs, containers []string) (*Project, error) {
	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET name = ?, project_type = ?, app_url = ?, compose_path = ?, repo_url = ?, node_ids_json = ?, containers_json = ? WHERE id = ?`,
		name, normalizeProjectType(projectType), appURL, composePath, repoURL, mustJSON(nodeIDs), mustJSON(containers), id,
	)
	if err != nil {
		return nil, err
	}
	return s.GetProject(ctx, id)
}

// ReconcileProjectContainerLinks synchronizes persisted container project_id rows with a project's container list.
func (s *Store) ReconcileProjectContainerLinks(ctx context.Context, projectID string, containerNames []string) error {
	wantSet := make(map[string]bool, len(containerNames))
	for _, raw := range containerNames {
		norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "/"))
		if norm != "" {
			wantSet[norm] = true
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	type rowItem struct {
		id        string
		name      string
		projectID string
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, name, project_id FROM containers`)
	if err != nil {
		return err
	}
	var items []rowItem
	for rows.Next() {
		var r rowItem
		if err := rows.Scan(&r.id, &r.name, &r.projectID); err != nil {
			rows.Close()
			return err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, r := range items {
		norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.name), "/"))
		inWant := wantSet[norm]
		if r.projectID == projectID && !inWant {
			if _, err := tx.ExecContext(ctx, `UPDATE containers SET project_id = '' WHERE id = ?`, r.id); err != nil {
				return err
			}
		} else if inWant && (r.projectID == "" || r.projectID == projectID) {
			if _, err := tx.ExecContext(ctx, `UPDATE containers SET project_id = ? WHERE id = ?`, projectID, r.id); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// AssignContainerProject links or unlinks a single container row to a project and updates projects.containers_json.
func (s *Store) AssignContainerProject(ctx context.Context, containerRowID, targetProjectID string) (*ContainerRecord, error) {
	containerRowID = strings.TrimSpace(containerRowID)
	targetProjectID = strings.TrimSpace(targetProjectID)

	var rawName string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM containers WHERE id = ?`, containerRowID).Scan(&rawName); err != nil {
		return nil, errors.New("container not found")
	}
	cleanName := strings.TrimPrefix(strings.TrimSpace(rawName), "/")

	if targetProjectID != "" {
		if _, err := s.GetProject(ctx, targetProjectID); err != nil {
			return nil, errors.New("target project not found")
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE containers SET project_id = ? WHERE id = ?`, targetProjectID, containerRowID); err != nil {
		return nil, err
	}

	type projRow struct {
		id             string
		containersJSON string
	}
	pRows, err := tx.QueryContext(ctx, `SELECT id, containers_json FROM projects`)
	if err != nil {
		return nil, err
	}
	var projects []projRow
	for pRows.Next() {
		var pr projRow
		if err := pRows.Scan(&pr.id, &pr.containersJSON); err != nil {
			pRows.Close()
			return nil, err
		}
		projects = append(projects, pr)
	}
	if err := pRows.Err(); err != nil {
		pRows.Close()
		return nil, err
	}
	pRows.Close()

	for _, pr := range projects {
		var names []string
		_ = json.Unmarshal([]byte(pr.containersJSON), &names)
		filtered := make([]string, 0, len(names)+1)
		seen := make(map[string]bool, len(names)+1)
		found := false
		for _, n := range names {
			trimmed := strings.TrimPrefix(strings.TrimSpace(n), "/")
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if strings.EqualFold(trimmed, cleanName) {
				found = true
				continue
			}
			if !seen[key] {
				seen[key] = true
				filtered = append(filtered, trimmed)
			}
		}

		changed := false
		if pr.id == targetProjectID {
			filtered = append(filtered, cleanName)
			changed = !found
		} else if found {
			changed = true
		}

		if changed {
			if _, err := tx.ExecContext(ctx, `UPDATE projects SET containers_json = ? WHERE id = ?`, mustJSON(filtered), pr.id); err != nil {
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	var c ContainerRecord
	err = s.db.QueryRowContext(ctx,
		`SELECT c.id, c.node_id, COALESCE(n.name, ''), c.container_id, c.name, c.image, c.state, c.status, c.ports,
		        c.cpu_pct, c.mem_used_mb, c.mem_limit_mb, c.net_rx_bps, c.net_tx_bps, c.restarts, c.project_id, c.updated_at
		 FROM containers c LEFT JOIN vps_nodes n ON n.id = c.node_id
		 WHERE c.id = ?`,
		containerRowID,
	).Scan(&c.ID, &c.NodeID, &c.NodeName, &c.ContainerID, &c.Name, &c.Image, &c.State, &c.Status, &c.Ports,
		&c.CPUPct, &c.MemUsedMB, &c.MemLimitMB, &c.NetRxBps, &c.NetTxBps, &c.Restarts, &c.ProjectID, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) SaveProjectAudit(ctx context.Context, id string, score int, auditJSON string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET health_score = ?, last_audit_json = ?, last_audit_at = ? WHERE id = ?`,
		score, auditJSON, time.Now().UTC(), id,
	)
	return err
}

// UpdateProjectAuditReport replaces the stored report without changing when the audit ran.
func (s *Store) UpdateProjectAuditReport(ctx context.Context, id string, score int, auditJSON string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE projects SET health_score = ?, last_audit_json = ? WHERE id = ?`, score, auditJSON, id)
	return err
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	return err
}

func (s *Store) SyncProjectManifest(ctx context.Context, id string, m protocol.NodosManifest) (*Project, error) {
	if m.Project.Name == "" || len(m.Environments) == 0 {
		return nil, errors.New("nodos.json requires project.name and at least one environment")
	}
	envName := "production"
	entry, ok := m.Environments[envName]
	if !ok {
		for k, v := range m.Environments {
			envName = k
			entry = v
			break
		}
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET name = ?, owner = ?, repo_url = ?, environment = ?, node_ids_json = ?, containers_json = ?, systemd_units_json = ?, compose_path = ?, manifest_json = ? WHERE id = ?`,
		m.Project.Name, m.Project.Owner, m.Project.Repository, envName,
		mustJSON(entry.VPSNodes), mustJSON(entry.Containers), mustJSON(entry.SystemdUnits), entry.ComposePath, mustJSON(m), id,
	)
	if err != nil {
		return nil, err
	}
	_ = s.EvaluateCompliance(ctx)
	return s.GetProject(ctx, id)
}

func (s *Store) AuthenticateProjectKey(ctx context.Context, rawKey string) (*Project, error) {
	hash := crypto.HashToken(rawKey)
	var id string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM projects WHERE ingest_key_hash = ?`, hash).Scan(&id); err != nil {
		return nil, errors.New("invalid ingest key")
	}
	return s.GetProject(ctx, id)
}

func (s *Store) RecordDeployment(ctx context.Context, d Deployment) (*Deployment, error) {
	if d.ID == "" {
		d.ID = "dep_" + uuid.NewString()[:10]
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	if d.Kind == "" {
		d.Kind = "deploy"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO deployments (id, project_id, environment, kind, commit_sha, previous_commit, branch, status, triggered_by, build_log, created_at, finished_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.ProjectID, d.Environment, d.Kind, d.CommitSHA, d.PreviousCommit, d.Branch, d.Status, d.TriggeredBy, d.BuildLog, d.CreatedAt, d.FinishedAt,
	)
	if err != nil {
		return nil, err
	}
	if d.Status == "succeeded" && d.CommitSHA != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE projects SET active_commit = ? WHERE id = ?`, d.CommitSHA, d.ProjectID)
	}
	return &d, nil
}

// FinishDeployment stores the final status, commits, and log of a running deployment.
func (s *Store) FinishDeployment(ctx context.Context, d Deployment) error {
	fin := time.Now().UTC()
	if d.FinishedAt != nil {
		fin = *d.FinishedAt
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE deployments SET status = ?, commit_sha = ?, previous_commit = ?, build_log = ?, finished_at = ? WHERE id = ?`,
		d.Status, d.CommitSHA, d.PreviousCommit, d.BuildLog, fin, d.ID,
	)
	if err != nil {
		return err
	}
	if d.Status == "succeeded" && d.CommitSHA != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE projects SET active_commit = ? WHERE id = ?`, d.CommitSHA, d.ProjectID)
	}
	return nil
}

// FailStaleDeployments marks deployments left "running" by a previous server process as failed.
func (s *Store) FailStaleDeployments(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE deployments SET status = 'failed', finished_at = ?,
		        build_log = build_log || char(10) || '[nodos] control plane restarted while this deployment was running; real outcome unknown, check the server.'
		 WHERE status = 'running'`, time.Now().UTC(),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) GetDeployment(ctx context.Context, id string) (*Deployment, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, environment, kind, commit_sha, previous_commit, branch, status, triggered_by, build_log, created_at, finished_at
		 FROM deployments WHERE id = ?`, id)
	return scanDeployment(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDeployment(sc rowScanner) (*Deployment, error) {
	var d Deployment
	var fin sql.NullTime
	if err := sc.Scan(&d.ID, &d.ProjectID, &d.Environment, &d.Kind, &d.CommitSHA, &d.PreviousCommit, &d.Branch, &d.Status, &d.TriggeredBy, &d.BuildLog, &d.CreatedAt, &fin); err != nil {
		return nil, err
	}
	if fin.Valid {
		t := fin.Time
		d.FinishedAt = &t
	}
	return &d, nil
}

func (s *Store) ListDeployments(ctx context.Context, projectID string) ([]Deployment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, environment, kind, commit_sha, previous_commit, branch, status, triggered_by, build_log, created_at, finished_at
		 FROM deployments WHERE project_id = ? ORDER BY created_at DESC LIMIT 50`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Deployment, 0)
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpsertSecret(ctx context.Context, vault *crypto.Vault, projectID, env, keyName, plainValue, updatedBy string) error {
	enc, err := vault.Encrypt(plainValue)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO secrets (id, project_id, environment, key_name, encrypted_value, version, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, 1, ?, ?)
		 ON CONFLICT(project_id, environment, key_name) DO UPDATE SET encrypted_value = excluded.encrypted_value, version = secrets.version + 1, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		uuid.NewString(), projectID, env, strings.TrimSpace(keyName), enc, updatedBy, now,
	)
	return err
}

// DeleteSecret removes one secret of a project and returns its key name. It returns sql.ErrNoRows when
// the project has no such secret.
func (s *Store) DeleteSecret(ctx context.Context, projectID, id string) (string, error) {
	var keyName string
	err := s.db.QueryRowContext(ctx, `DELETE FROM secrets WHERE id = ? AND project_id = ? RETURNING key_name`, id, projectID).Scan(&keyName)
	return keyName, err
}

func (s *Store) ListSecrets(ctx context.Context, vault *crypto.Vault, projectID string, reveal bool) ([]SecretEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, environment, key_name, encrypted_value, version, updated_by, updated_at
		 FROM secrets WHERE project_id = ? ORDER BY key_name ASC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SecretEntry, 0)
	for rows.Next() {
		var sec SecretEntry
		if err := rows.Scan(&sec.ID, &sec.ProjectID, &sec.Environment, &sec.KeyName, &sec.EncryptedValue, &sec.Version, &sec.UpdatedBy, &sec.UpdatedAt); err != nil {
			return nil, err
		}
		sec.MaskedValue = "••••••••"
		if reveal {
			if plain, err := vault.Decrypt(sec.EncryptedValue); err == nil {
				sec.PlainValue = plain
				if len(plain) > 4 {
					sec.MaskedValue = plain[:2] + "••••" + plain[len(plain)-2:]
				}
			}
		}
		out = append(out, sec)
	}
	return out, rows.Err()
}

// EvaluateCompliance refreshes every project's compliance_status based on heartbeats and linked containers/endpoints.
func (s *Store) EvaluateCompliance(ctx context.Context) error {
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return err
	}
	containers, err := s.ListContainers(ctx, "")
	if err != nil {
		return err
	}
	endpoints, err := s.ListAPIEndpoints(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()

	for _, p := range projects {
		status := "Stale"
		hasRecentSDK := p.LastHeartbeatAt != nil && now.Sub(*p.LastHeartbeatAt) <= 90*time.Second
		runningCnt := 0
		unhealthyCnt := 0
		for _, c := range containers {
			if c.ProjectID == p.ID {
				if strings.EqualFold(c.State, "running") {
					runningCnt++
				} else {
					unhealthyCnt++
				}
			}
		}
		epHealthy := 0
		epDown := 0
		for _, ep := range endpoints {
			if ep.ProjectID == p.ID {
				if ep.Status == "healthy" {
					epHealthy++
				} else if ep.Status == "down" {
					epDown++
				}
			}
		}

		hasRecentAudit := p.ProjectType == "static" && p.AppURL != "" && p.LastAuditAt != nil && now.Sub(*p.LastAuditAt) <= 24*time.Hour && p.HealthScore >= 70
		if hasRecentSDK || runningCnt > 0 || epHealthy > 0 || hasRecentAudit {
			if unhealthyCnt > 0 || epDown > 0 {
				status = "Degraded"
			} else {
				status = "Connected"
			}
		}
		if status != p.ComplianceStatus {
			_, _ = s.db.ExecContext(ctx, `UPDATE projects SET compliance_status = ? WHERE id = ?`, status, p.ID)
		}
	}
	return nil
}

func (s *Store) GetOverviewStats(ctx context.Context, rangeParam string) (*OverviewStats, error) {
	window := 15 * time.Minute
	windowMins := int64(15)
	useHistorical := false
	switch strings.ToLower(strings.TrimSpace(rangeParam)) {
	case "24h":
		window = 24 * time.Hour
		windowMins = 24 * 60
		useHistorical = true
	case "7d":
		window = 7 * 24 * time.Hour
		windowMins = 7 * 24 * 60
		useHistorical = true
	}
	cutoff := time.Now().UTC().Add(-window)

	nodes, err := s.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	containers, err := s.ListContainers(ctx, "")
	if err != nil {
		return nil, err
	}
	dbs, err := s.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	eps, err := s.ListAPIEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	incidents, err := s.ListIncidents(ctx, "open")
	if err != nil {
		return nil, err
	}

	histMap := make(map[string]struct {
		cpu      float64
		memUsed  uint64
		memTotal uint64
		diskPct  float64
	})
	if useHistorical {
		rows, hErr := s.db.QueryContext(ctx,
			`SELECT node_id, COALESCE(AVG(cpu_pct), 0), COALESCE(AVG(mem_used_bytes), 0), COALESCE(AVG(mem_total_bytes), 0), COALESCE(AVG(disk_used_pct), 0)
			 FROM node_metrics WHERE time >= ? GROUP BY node_id`,
			cutoff,
		)
		if hErr == nil {
			defer rows.Close()
			for rows.Next() {
				var nid string
				var cpu, mu, mt, dp float64
				if rows.Scan(&nid, &cpu, &mu, &mt, &dp) == nil {
					histMap[nid] = struct {
						cpu      float64
						memUsed  uint64
						memTotal uint64
						diskPct  float64
					}{
						cpu:      cpu,
						memUsed:  uint64(mu),
						memTotal: uint64(mt),
						diskPct:  dp,
					}
				}
			}
		}
	}

	stats := &OverviewStats{
		NodesTotal:         len(nodes),
		ProjectsTotal:      len(projects),
		ContainersTotal:    len(containers),
		DatabasesTotal:     len(dbs),
		EndpointsTotal:     len(eps),
		OpenIncidents:      len(incidents),
		LatencyTrendMs:     make([]float64, 0),
		UnlinkedContainers: make([]ContainerRecord, 0),
		RecentIncidents:    incidents,
		NodeSummaries:      nodes,
		ProjectSummaries:   projects,
	}

	var cpuSum, memSum float64
	var metricNodes int
	for i := range stats.NodeSummaries {
		n := &stats.NodeSummaries[i]
		if n.Status == "online" {
			stats.NodesOnline++
		}
		if useHistorical {
			if h, ok := histMap[n.ID]; ok && h.memTotal > 0 {
				var hm protocol.HostMetrics
				if n.LatestMetrics != nil {
					hm = *n.LatestMetrics
				}
				hm.CPUPct = h.cpu
				hm.MemUsedBytes = h.memUsed
				hm.MemTotalBytes = h.memTotal
				hm.DiskUsedPct = h.diskPct
				n.LatestMetrics = &hm
			}
		}
		if n.LatestMetrics != nil && n.LatestMetrics.MemTotalBytes > 0 {
			cpuSum += n.LatestMetrics.CPUPct
			memSum += (float64(n.LatestMetrics.MemUsedBytes) / float64(n.LatestMetrics.MemTotalBytes)) * 100
			metricNodes++
		}
	}
	if metricNodes > 0 {
		stats.AvgCPUPct = cpuSum / float64(metricNodes)
		stats.AvgMemPct = memSum / float64(metricNodes)
	}

	for _, p := range projects {
		switch p.ComplianceStatus {
		case "Connected":
			stats.ProjectsConnected++
		case "Degraded":
			stats.ProjectsDegraded++
		default:
			stats.ProjectsStale++
		}
	}

	for _, c := range containers {
		if strings.EqualFold(c.State, "running") {
			stats.ContainersRunning++
		}
		if c.ProjectID == "" {
			stats.UnlinkedWorkloads++
			stats.UnlinkedContainers = append(stats.UnlinkedContainers, c)
		}
	}

	for _, ep := range eps {
		if ep.Paused {
			stats.EndpointsTotal--
		} else if ep.Status == "healthy" || ep.Status == "degraded" {
			stats.EndpointsHealthy++ // slow still counts as up
		}
	}

	// Aggregate API traffic across the selected window
	var totalReq, err5 int64
	var avgP95 sql.NullFloat64
	_ = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(req_count), 0), COALESCE(SUM(err_5xx), 0), AVG(p95_ms)
		 FROM api_metrics WHERE time >= ?`,
		cutoff,
	).Scan(&totalReq, &err5, &avgP95)
	stats.TotalRPM = totalReq / windowMins
	if totalReq > 0 {
		stats.ErrorRatePct = (float64(err5) / float64(totalReq)) * 100
	}
	if avgP95.Valid {
		stats.AvgP95Ms = avgP95.Float64
	}

	// Real latency trend from api_metrics (latest 12 in window), or synthetic endpoint checks as fallback
	if tRows, tErr := s.db.QueryContext(ctx,
		`SELECT p95_ms FROM api_metrics WHERE time >= ? ORDER BY time DESC LIMIT 12`,
		cutoff,
	); tErr == nil {
		desc := make([]float64, 0, 12)
		for tRows.Next() {
			var p95 float64
			if tRows.Scan(&p95) == nil {
				desc = append(desc, p95)
			}
		}
		tRows.Close()
		for i := len(desc) - 1; i >= 0; i-- {
			stats.LatencyTrendMs = append(stats.LatencyTrendMs, desc[i])
		}
	}
	if len(stats.LatencyTrendMs) == 0 {
		if eRows, eErr := s.db.QueryContext(ctx,
			`SELECT last_latency_ms FROM api_endpoints WHERE last_latency_ms > 0 ORDER BY last_checked_at ASC LIMIT 12`,
		); eErr == nil {
			for eRows.Next() {
				var lat float64
				if eRows.Scan(&lat) == nil {
					stats.LatencyTrendMs = append(stats.LatencyTrendMs, lat)
				}
			}
			eRows.Close()
		}
	}
	return stats, nil
}

var (
	reSQLBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reSQLLineComment  = regexp.MustCompile(`(?m)--[^\n]*`)
	reSQLWhitespace   = regexp.MustCompile(`\s+`)
	reSQLForbidden    = regexp.MustCompile(`\b(INSERT|UPDATE|DELETE|DROP|ALTER|TRUNCATE|GRANT|REVOKE|CREATE|REPLACE|ATTACH|DETACH|COPY|VACUUM|CALL|DO|EXECUTE|PREPARE|SET|LOCK|MERGE|INTO|REINDEX|CLUSTER|ANALYZE|PG_READ_FILE|PG_READ_BINARY_FILE|PG_LS_DIR|PG_STAT_FILE|PG_EXECUTE_SERVER_PROGRAM|PG_SLEEP|LO_IMPORT|LO_EXPORT|DBLINK|DBLINK_EXEC|LOAD_EXTENSION|SLEEP|BENCHMARK|RANDOMBLOB|ZEROBLOB)\b`)
)

// ValidateReadOnlySQL strips comments, rejects multi-statements, and enforces strict read-only SQL boundaries.
func ValidateReadOnlySQL(query string) error {
	if strings.ContainsRune(query, '\x00') {
		return errors.New("query contains null byte")
	}
	if len(query) > 8192 {
		return errors.New("query exceeds 8192 byte limit")
	}
	if strings.Contains(query, "/*") && !strings.Contains(query, "*/") {
		return errors.New("unterminated SQL block comment")
	}

	cleaned := reSQLBlockComment.ReplaceAllString(query, " ")
	cleaned = reSQLLineComment.ReplaceAllString(cleaned, " ")
	cleaned = strings.TrimSpace(reSQLWhitespace.ReplaceAllString(cleaned, " "))
	if cleaned == "" {
		return errors.New("query cannot be empty")
	}

	upper := strings.ToUpper(cleaned)
	allowedPrefixes := []string{"SELECT", "EXPLAIN", "SHOW", "PRAGMA", "WITH"}
	ok := false
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(upper, p+" ") || upper == p {
			ok = true
			break
		}
	}
	if !ok {
		return errors.New("only read-only queries (SELECT, EXPLAIN, SHOW, PRAGMA) are permitted")
	}
	if strings.HasPrefix(upper, "PRAGMA") && strings.Contains(upper, "=") {
		return errors.New("mutating PRAGMA assignment is forbidden")
	}
	if m := reSQLForbidden.FindString(upper); m != "" {
		return fmt.Errorf("forbidden SQL keyword or function detected: %s", m)
	}
	if strings.Contains(strings.TrimSuffix(cleaned, ";"), ";") {
		return errors.New("multiple statements are not allowed")
	}
	return nil
}

func decodeUpdates(raw string) *protocol.UpdateStatus {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var u protocol.UpdateStatus
	if json.Unmarshal([]byte(raw), &u) != nil {
		return nil
	}
	return &u
}

// SetProjectActiveCommit records which commit is running after a rollback.
func (s *Store) SetProjectActiveCommit(ctx context.Context, projectID, commit string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE projects SET active_commit = ? WHERE id = ?`, commit, projectID)
	return err
}
