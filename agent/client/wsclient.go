package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/reynboo/nodos/agent/collector"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

type AgentConfig struct {
	ServerURL   string `json:"server_url"`
	NodeID      string `json:"node_id"`
	NodeName    string `json:"node_name"`
	AgentSecret string `json:"agent_secret"`
}

type Runner struct {
	cfg             AgentConfig
	configPath      string
	version         string
	log             *slog.Logger
	host            *collector.HostCollector
	docker          *collector.DockerCollector
	metricsInterval time.Duration

	writeMu    sync.Mutex
	bufMu      sync.Mutex
	offlineBuf []protocol.Envelope

	cacheMu             sync.Mutex
	lastProcAt          time.Time
	lastDockerAt        time.Time
	lastSystemdAt       time.Time
	lastCronAt          time.Time
	lastUpdatesAt       time.Time
	lastSecurityAt      time.Time
	readySecurity       *protocol.HostSecurity // finished snapshot waiting for the next batch
	readyUpdates        *protocol.UpdateStatus // same, for the package update check
	cachedDockerStatus  string
	cachedSystemdStatus string

	// Slow samplers, fields so tests can replace them.
	sampleUpdates  func(context.Context) *protocol.UpdateStatus
	sampleSecurity func(context.Context) *protocol.HostSecurity
}

func NewRunner(cfg AgentConfig, configPath, version string, log *slog.Logger) *Runner {
	interval := 10 * time.Second
	if raw := strings.TrimSpace(os.Getenv("NODOS_METRICS_INTERVAL_SEC")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil {
			if sec < 5 {
				sec = 5
			}
			interval = time.Duration(sec) * time.Second
		}
	}
	return &Runner{
		cfg:             cfg,
		configPath:      configPath,
		version:         version,
		log:             log,
		host:            collector.NewHostCollector(),
		docker:          collector.NewDockerCollector(""),
		metricsInterval: interval,
		sampleUpdates:   collector.SampleOSUpdates,
		sampleSecurity:  collector.SampleHostSecurity,
	}
}

func LoadConfig(path string) (AgentConfig, error) {
	var cfg AgentConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(raw, &cfg)
	return cfg, err
}

func SaveConfig(path string, cfg AgentConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func Enroll(ctx context.Context, serverURL, token, nodeName string) (AgentConfig, error) {
	hostname, _ := os.Hostname()
	body, _ := json.Marshal(map[string]string{
		"token":     token,
		"hostname":  hostname,
		"node_name": nodeName,
	})
	endpoint := strings.TrimRight(serverURL, "/") + "/api/v1/agents/enroll"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return AgentConfig{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return AgentConfig{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return AgentConfig{}, fmt.Errorf("enroll failed (%d): %s", resp.StatusCode, string(b))
	}
	var res struct {
		NodeID      string `json:"node_id"`
		NodeName    string `json:"node_name"`
		AgentSecret string `json:"agent_secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return AgentConfig{}, err
	}
	if res.NodeID == "" || res.AgentSecret == "" {
		return AgentConfig{}, errors.New("incomplete enroll response")
	}
	return AgentConfig{
		ServerURL:   strings.TrimRight(serverURL, "/"),
		NodeID:      res.NodeID,
		NodeName:    res.NodeName,
		AgentSecret: res.AgentSecret,
	}, nil
}

const (
	maxOfflineMetricsBuffer = 60
	dockerSampleInterval    = 20 * time.Second
	processSampleInterval   = 30 * time.Second
	systemdSampleInterval   = 60 * time.Second
	cronSampleInterval      = 60 * time.Second
	updatesSampleInterval   = 6 * time.Hour
	securitySampleInterval  = 10 * time.Minute
)

func (r *Runner) Run(ctx context.Context) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		err := r.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 20*time.Second {
			backoff = time.Second
		}
		if err != nil {
			r.log.Warn("agent connection closed, reconnecting", "err", err, "backoff", backoff.String())
			if env, berr := r.buildEnvelope(protocol.MsgMetricsBatch, uuid.NewString(), r.sampleMetricsPayload(ctx)); berr == nil {
				r.enqueueOfflineMetric(env)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (r *Runner) connectAndServe(ctx context.Context) error {
	wsURL, err := toWSURL(r.cfg.ServerURL, "/ws/agent")
	if err != nil {
		return err
	}

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-Nodos-Node-ID":      []string{r.cfg.NodeID},
			"X-Nodos-Agent-Secret": []string{r.cfg.AgentSecret},
		},
	})
	cancel()
	if err != nil {
		return err
	}
	conn.SetReadLimit(4 * 1024 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")

	r.log.Info("connected to control plane", "server", wsURL, "node_id", r.cfg.NodeID)

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	defer sessionCancel()

	// Flush offline metrics first so the fresh live snapshot becomes latest, then send heartbeat.
	r.invalidateCache("all")
	if err := r.flushOfflineMetrics(sessionCtx, conn); err != nil {
		return err
	}
	if err := r.sendMetrics(sessionCtx, conn); err != nil {
		return err
	}
	if err := r.sendHeartbeat(sessionCtx, conn); err != nil {
		return err
	}

	// Periodic heartbeat and metric pushers
	go func() {
		hbTicker := time.NewTicker(30 * time.Second)
		metTicker := time.NewTicker(r.metricsInterval)
		defer hbTicker.Stop()
		defer metTicker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-hbTicker.C:
				if err := r.sendHeartbeat(sessionCtx, conn); err != nil {
					sessionCancel()
					return
				}
			case <-metTicker.C:
				if err := r.sendMetrics(sessionCtx, conn); err != nil {
					sessionCancel()
					return
				}
			}
		}
	}()

	// Inbound command loop
	for {
		_, data, err := conn.Read(sessionCtx)
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		if env.Type == protocol.MsgCommandReq {
			var cmdReq protocol.CommandRequest
			if json.Unmarshal(env.Payload, &cmdReq) == nil {
				go func(req protocol.CommandRequest) {
					resp := r.handleCommand(sessionCtx, req)
					_ = r.sendEnvelope(sessionCtx, conn, protocol.MsgCommandResp, req.CommandID, resp)
				}(cmdReq)
			}
		}
	}
}

func (r *Runner) invalidateCache(kind string) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	switch kind {
	case "docker":
		r.lastDockerAt = time.Time{}
	case "systemd":
		r.lastSystemdAt = time.Time{}
	case "all":
		r.lastProcAt = time.Time{}
		r.lastDockerAt = time.Time{}
		r.lastSystemdAt = time.Time{}
		r.lastCronAt = time.Time{}
	}
}

func (r *Runner) sendHeartbeat(ctx context.Context, conn *websocket.Conn) error {
	hostname, _ := os.Hostname()
	r.cacheMu.Lock()
	dockerSt := r.cachedDockerStatus
	systemdSt := r.cachedSystemdStatus
	r.cacheMu.Unlock()
	if dockerSt == "" {
		dockerSt = "unknown"
	}
	if systemdSt == "" {
		systemdSt = "unknown"
	}
	hb := protocol.HeartbeatPayload{
		Hostname:      hostname,
		AgentVersion:  r.version,
		Spec:          r.host.DiscoverSpec(),
		DockerStatus:  dockerSt,
		SystemdStatus: systemdSt,
	}
	return r.sendEnvelope(ctx, conn, protocol.MsgHeartbeat, uuid.NewString(), hb)
}

func (r *Runner) sampleMetricsPayload(ctx context.Context) protocol.MetricsBatchPayload {
	now := time.Now()
	r.cacheMu.Lock()
	needDocker := r.lastDockerAt.IsZero() || now.Sub(r.lastDockerAt) >= dockerSampleInterval
	needProc := r.lastProcAt.IsZero() || now.Sub(r.lastProcAt) >= processSampleInterval
	needSystemd := r.lastSystemdAt.IsZero() || now.Sub(r.lastSystemdAt) >= systemdSampleInterval
	needCron := r.lastCronAt.IsZero() || now.Sub(r.lastCronAt) >= cronSampleInterval
	needUpdates := r.lastUpdatesAt.IsZero() || now.Sub(r.lastUpdatesAt) >= updatesSampleInterval
	// Count again soon after an update from Nodos ends, even if this agent was restarted by it.
	if done := collector.OSUpdateLogTime(); done.After(r.lastUpdatesAt) && now.Sub(done) > 5*time.Second {
		needUpdates = true
	}
	if needUpdates {
		// Claim the slot before sampling so a concurrent sample does not run the package manager twice.
		r.lastUpdatesAt = now
	}
	needSecurity := r.lastSecurityAt.IsZero() || now.Sub(r.lastSecurityAt) >= securitySampleInterval
	if needSecurity {
		r.lastSecurityAt = now
	}
	security := r.readySecurity
	r.readySecurity = nil
	updates := r.readyUpdates
	r.readyUpdates = nil
	r.cacheMu.Unlock()

	payload := protocol.MetricsBatchPayload{
		Host:     r.host.SampleHost(),
		Security: security,
		Updates:  updates,
	}

	if needDocker {
		containers, dockerSt := r.docker.ListContainers(ctx)
		payload.Containers = containers
		r.cacheMu.Lock()
		r.lastDockerAt = now
		r.cachedDockerStatus = dockerSt
		r.cacheMu.Unlock()
	}
	if needProc {
		payload.Processes = r.host.SampleProcesses(15)
		r.cacheMu.Lock()
		r.lastProcAt = now
		r.cacheMu.Unlock()
	}
	if needSystemd {
		systemdUnits, systemdSt := collector.SampleSystemdUnits(ctx, 25)
		payload.Systemd = systemdUnits
		r.cacheMu.Lock()
		r.lastSystemdAt = now
		r.cachedSystemdStatus = systemdSt
		r.cacheMu.Unlock()
	}
	if needCron {
		payload.CronJobs = collector.SampleCronJobs(ctx)
		r.cacheMu.Lock()
		r.lastCronAt = now
		r.cacheMu.Unlock()
	}
	if needUpdates || needSecurity {
		go r.sampleSlow(ctx, needUpdates, needSecurity)
	}
	return payload
}

// sampleSlow runs the checks that can take many seconds on a busy host (package manager, a day of
// SSH logs) beside the metrics loop: the control plane drops a connection that stays silent too long.
// They run one after the other because their child processes share the agent's small memory limit.
// Each result goes out with the next batch.
func (r *Runner) sampleSlow(ctx context.Context, updates, security bool) {
	if updates {
		st := r.sampleUpdates(ctx)
		r.cacheMu.Lock()
		if ctx.Err() != nil {
			r.lastUpdatesAt = time.Time{} // cut short by a reconnect: sample again
		} else {
			r.readyUpdates = st
		}
		r.cacheMu.Unlock()
	}
	if security {
		snap := r.sampleSecurity(ctx)
		r.cacheMu.Lock()
		if ctx.Err() != nil {
			r.lastSecurityAt = time.Time{}
		} else {
			r.readySecurity = snap
		}
		r.cacheMu.Unlock()
	}
}

func (r *Runner) sendMetrics(ctx context.Context, conn *websocket.Conn) error {
	env, err := r.buildEnvelope(protocol.MsgMetricsBatch, uuid.NewString(), r.sampleMetricsPayload(ctx))
	if err != nil {
		return err
	}
	if err := r.writeEnvelope(ctx, conn, env); err != nil {
		r.enqueueOfflineMetric(env)
		return err
	}
	return nil
}

func (r *Runner) buildEnvelope(msgType, id string, payload any) (protocol.Envelope, error) {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return protocol.Envelope{}, err
	}
	return protocol.Envelope{
		Type:      msgType,
		ID:        id,
		NodeID:    r.cfg.NodeID,
		Timestamp: time.Now().UTC(),
		Payload:   rawPayload,
	}, nil
}

func (r *Runner) writeEnvelope(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) error {
	wire, err := json.Marshal(env)
	if err != nil {
		return err
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, wire)
}

func (r *Runner) sendEnvelope(ctx context.Context, conn *websocket.Conn, msgType, id string, payload any) error {
	env, err := r.buildEnvelope(msgType, id, payload)
	if err != nil {
		return err
	}
	return r.writeEnvelope(ctx, conn, env)
}

func (r *Runner) enqueueOfflineMetric(env protocol.Envelope) {
	r.bufMu.Lock()
	defer r.bufMu.Unlock()
	r.offlineBuf = append(r.offlineBuf, env)
	if len(r.offlineBuf) > maxOfflineMetricsBuffer {
		r.offlineBuf = r.offlineBuf[len(r.offlineBuf)-maxOfflineMetricsBuffer:]
	}
}

func (r *Runner) flushOfflineMetrics(ctx context.Context, conn *websocket.Conn) error {
	r.bufMu.Lock()
	if len(r.offlineBuf) == 0 {
		r.bufMu.Unlock()
		return nil
	}
	pending := make([]protocol.Envelope, len(r.offlineBuf))
	copy(pending, r.offlineBuf)
	r.offlineBuf = nil
	r.bufMu.Unlock()

	for i, env := range pending {
		if err := r.writeEnvelope(ctx, conn, env); err != nil {
			r.bufMu.Lock()
			combined := append(pending[i:], r.offlineBuf...)
			if len(combined) > maxOfflineMetricsBuffer {
				combined = combined[len(combined)-maxOfflineMetricsBuffer:]
			}
			r.offlineBuf = combined
			r.bufMu.Unlock()
			return err
		}
	}
	return nil
}

func (r *Runner) handleCommand(ctx context.Context, req protocol.CommandRequest) protocol.CommandResponse {
	resp := protocol.CommandResponse{CommandID: req.CommandID}
	switch req.Action {
	case "docker_action":
		err := r.docker.ContainerAction(ctx, req.Target, req.Args["op"])
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		r.invalidateCache("docker")
		resp.Success = true
		resp.Stdout = fmt.Sprintf("docker %s on %s succeeded", req.Args["op"], req.Target)

	case "docker_logs":
		logs, err := r.docker.ContainerLogs(ctx, req.Target, req.Args["tail"])
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = logs

	case "compose_read":
		content, err := collector.ReadComposeFile(req.Target)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = content

	case "compose_apply":
		out, err := collector.ApplyComposeFile(ctx, req.Target, req.Args["content"], req.Args["apply"] == "true")
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		if req.Args["apply"] == "true" {
			r.invalidateCache("docker")
		}
		resp.Success = true

	case "systemd_action":
		out, err := collector.SystemdAction(ctx, req.Target, req.Args["op"])
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		r.invalidateCache("systemd")
		resp.Success = true

	case "systemd_logs":
		out, err := collector.SystemdLogs(ctx, req.Target, req.Args["lines"])
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	case "process_signal":
		pid, err := strconv.Atoi(req.Target)
		if err != nil || pid <= 1 {
			resp.Error = "invalid pid"
			return resp
		}
		if err := signalProcess(pid, req.Args["signal"] == "SIGKILL"); err != nil {
			resp.Error = err.Error()
			return resp
		}
		r.invalidateCache("all")
		resp.Success = true
		resp.Stdout = fmt.Sprintf("sent signal to pid %d", pid)

	case "process_stop_permanent":
		out, err := r.stopProcessPermanently(ctx, req.Target)
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		r.invalidateCache("all")
		resp.Success = true

	case "shell_exec":
		cmdText := req.Target
		if cmdText == "" {
			cmdText = req.Args["cmd"]
		}
		cmdText = normalizeShellCommand(cmdText)
		if err := security.ValidateSafeShellCommand(cmdText); err != nil {
			resp.ExitCode = 126
			resp.Error = err.Error()
			return resp
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "sh", "-c", cmdText).CombinedOutput()
		if len(out) > 65536 {
			out = out[:65536]
		}
		resp.Stdout = string(out)
		if err != nil {
			resp.ExitCode = 1
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	case "db_backup":
		// Long jobs must not die when the websocket reconnects halfway through.
		res, err := collector.BackupDatabase(context.WithoutCancel(ctx), req.Target, req.Args)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = res.FilePath
		if raw, merr := json.Marshal(res); merr == nil {
			resp.Data = raw
		}

	case "db_restore":
		out, err := collector.RestoreDatabase(context.WithoutCancel(ctx), req.Target, req.Args)
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	case "db_query":
		out, err := collector.QueryReadOnly(ctx, req.Target, req.Args)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = out

	case "db_health":
		rep, err := collector.CheckDatabaseHealth(ctx, req.Target, req.Args)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = rep.Detail
		if raw, merr := json.Marshal(rep); merr == nil {
			resp.Data = raw
		}

	case "db_inspect_container":
		dbName, user, err := collector.InspectDockerDBMeta(ctx, req.Target, req.Args["engine"])
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		if raw, merr := json.Marshal(map[string]string{
			"db_name":  dbName,
			"username": user,
		}); merr == nil {
			resp.Data = raw
		}

	case "deploy_run":
		res, logs, err := collector.RunDeploy(context.WithoutCancel(ctx), req.Target, req.Args)
		resp.Stdout = logs
		if raw, merr := json.Marshal(res); merr == nil {
			resp.Data = raw
		}
		r.invalidateCache("docker")
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	case "os_update_start":
		if err := collector.StartOSUpdate(ctx, req.Args["scope"]); err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	case "os_update_status":
		raw, err := json.Marshal(collector.OSUpdateStatus(ctx))
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Data = raw

	case "project_inspect":
		res, err := collector.InspectProject(ctx, req.Target)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		if raw, merr := json.Marshal(res); merr == nil {
			resp.Data = raw
		}

	default:
		resp.Error = "unknown command action: " + req.Action
	}
	return resp
}

func (r *Runner) stopProcessPermanently(ctx context.Context, targetPID string) (string, error) {
	pid, err := strconv.Atoi(strings.TrimSpace(targetPID))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return "", errors.New("cannot stop PID 1 or active nodos-agent process")
	}
	procBase := strings.TrimSpace(os.Getenv("NODOS_HOST_PROC"))
	if procBase == "" {
		procBase = "/proc"
	}
	commBytes, _ := os.ReadFile(filepath.Join(procBase, strconv.Itoa(pid), "comm"))
	comm := strings.TrimSpace(string(commBytes))
	if isProtectedProcess(comm) {
		return "", fmt.Errorf("protected core system process (%s) cannot be stopped from Nodos", comm)
	}
	cgroupBytes, _ := os.ReadFile(filepath.Join(procBase, strconv.Itoa(pid), "cgroup"))
	if unit := extractSystemdUnitFromCgroup(string(cgroupBytes)); unit != "" {
		if isProtectedSystemdUnit(unit) {
			return "", fmt.Errorf("protected systemd unit (%s) cannot be disabled from Nodos", unit)
		}
		if err := security.ValidateUnitName(unit); err != nil {
			return "", err
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "systemctl", "disable", "--now", unit).CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("systemctl disable --now %s failed: %w", unit, err)
		}
		return fmt.Sprintf("permanently disabled and stopped systemd unit %s (PID %d, %s)\n%s", unit, pid, comm, strings.TrimSpace(string(out))), nil
	}

	if err := signalProcess(pid, false); err != nil {
		return "", err
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(150 * time.Millisecond)
		if !processAlive(pid) {
			return fmt.Sprintf("terminated standalone process PID %d (%s) with SIGTERM", pid, comm), nil
		}
	}
	if err := signalProcess(pid, true); err != nil && processAlive(pid) {
		return "", err
	}
	return fmt.Sprintf("force-killed standalone process PID %d (%s) with SIGKILL", pid, comm), nil
}

func isProtectedProcess(comm string) bool {
	switch strings.ToLower(strings.TrimSpace(comm)) {
	case "systemd", "init", "sshd", "nodos-agent", "cloudflared", "dockerd", "containerd", "dbus-daemon", "systemd-journald", "systemd-udevd", "systemd-logind":
		return true
	default:
		return false
	}
}

func isProtectedSystemdUnit(unit string) bool {
	low := strings.ToLower(strings.TrimSpace(unit))
	if strings.HasPrefix(low, "systemd-") || strings.HasPrefix(low, "user@") || strings.HasPrefix(low, "getty@") {
		return true
	}
	switch low {
	case "ssh.service", "sshd.service", "nodos-agent.service", "cloudflared.service", "docker.service", "containerd.service", "dbus.service":
		return true
	default:
		return false
	}
}

func extractSystemdUnitFromCgroup(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		cgPath := parts[2]
		if !strings.Contains(cgPath, "/system.slice/") {
			continue
		}
		segs := strings.Split(cgPath, "/")
		for i := len(segs) - 1; i >= 0; i-- {
			seg := strings.TrimSpace(segs[i])
			if strings.HasSuffix(seg, ".service") {
				return seg
			}
		}
	}
	return ""
}

func stripSudoPrefix(cmdText string, isRoot bool) string {
	trimmed := strings.TrimSpace(cmdText)
	if !isRoot {
		return trimmed
	}
	if trimmed != "sudo" && !strings.HasPrefix(trimmed, "sudo ") && !strings.HasPrefix(trimmed, "sudo\t") {
		return trimmed
	}
	afterSudo := strings.TrimLeft(trimmed[len("sudo"):], " \t")
	for strings.HasPrefix(afterSudo, "-") {
		if strings.HasPrefix(afterSudo, "-u") {
			return trimmed
		}
		sp := strings.IndexAny(afterSudo, " \t")
		if sp < 0 {
			return trimmed
		}
		flag := afterSudo[:sp]
		if flag != "-n" && flag != "-E" && flag != "--non-interactive" && flag != "--preserve-env" {
			return trimmed
		}
		afterSudo = strings.TrimLeft(afterSudo[sp:], " \t")
	}
	if afterSudo == "" {
		return trimmed
	}
	return afterSudo
}

func normalizeShellCommand(cmdText string) string {
	return stripSudoPrefix(cmdText, os.Geteuid() == 0)
}

func toWSURL(serverURL, p string) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http", "":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + p
	return u.String(), nil
}
