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
	"syscall"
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
	cfg        AgentConfig
	configPath string
	version    string
	log        *slog.Logger
	host       *collector.HostCollector
	docker     *collector.DockerCollector

	writeMu    sync.Mutex
	bufMu      sync.Mutex
	offlineBuf []protocol.Envelope
}

func NewRunner(cfg AgentConfig, configPath, version string, log *slog.Logger) *Runner {
	return &Runner{
		cfg:        cfg,
		configPath: configPath,
		version:    version,
		log:        log,
		host:       collector.NewHostCollector(),
		docker:     collector.NewDockerCollector(""),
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

const maxOfflineMetricsBuffer = 200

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

	// Send initial heartbeat, flush buffered offline metrics, and push current snapshot.
	if err := r.sendHeartbeat(sessionCtx, conn); err != nil {
		return err
	}
	if err := r.flushOfflineMetrics(sessionCtx, conn); err != nil {
		return err
	}
	if err := r.sendMetrics(sessionCtx, conn); err != nil {
		return err
	}

	// Periodic heartbeat and metric pushers
	go func() {
		hbTicker := time.NewTicker(15 * time.Second)
		metTicker := time.NewTicker(5 * time.Second)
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

func (r *Runner) sendHeartbeat(ctx context.Context, conn *websocket.Conn) error {
	hostname, _ := os.Hostname()
	_, dockerSt := r.docker.ListContainers(ctx)
	_, systemdSt := collector.SampleSystemdUnits(ctx, 1)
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
	containers, _ := r.docker.ListContainers(ctx)
	systemdUnits, _ := collector.SampleSystemdUnits(ctx, 25)
	return protocol.MetricsBatchPayload{
		Host:       r.host.SampleHost(),
		Processes:  r.host.SampleProcesses(15),
		Containers: containers,
		Systemd:    systemdUnits,
		CronJobs:   collector.SampleCronJobs(ctx),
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
		resp.Success = true

	case "systemd_action":
		out, err := collector.SystemdAction(ctx, req.Target, req.Args["op"])
		resp.Stdout = out
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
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
		sig := syscall.SIGTERM
		if req.Args["signal"] == "SIGKILL" {
			sig = syscall.SIGKILL
		}
		if err := syscall.Kill(pid, sig); err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = fmt.Sprintf("sent signal to pid %d", pid)

	case "shell_exec":
		cmdText := req.Target
		if cmdText == "" {
			cmdText = req.Args["cmd"]
		}
		cmdText = normalizeShellCommand(cmdText)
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
		path, sha, sizeBytes, err := collector.BackupDatabase(ctx, req.Target, req.Args)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true
		resp.Stdout = path
		if raw, merr := json.Marshal(map[string]any{
			"file_path":       path,
			"checksum_sha256": sha,
			"size_bytes":      sizeBytes,
		}); merr == nil {
			resp.Data = raw
		}

	case "db_restore":
		out, err := collector.RestoreDatabase(ctx, req.Target, req.Args)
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

	case "deploy_run":
		cleanCompose, err := security.ValidateComposePath(req.Target)
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		dir := filepath.Dir(cleanCompose)
		cmdCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
		defer cancel()

		var logs strings.Builder
		if _, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
			gitCmd := exec.CommandContext(cmdCtx, "git", "pull", "--ff-only")
			gitCmd.Dir = dir
			out, gerr := gitCmd.CombinedOutput()
			logs.Write(out)
			if gerr != nil {
				resp.Stdout = logs.String()
				resp.Error = gerr.Error()
				return resp
			}
		}
		dcCmd := exec.CommandContext(cmdCtx, "docker", "compose", "-f", cleanCompose, "up", "-d", "--build")
		dcCmd.Dir = dir
		out, err := dcCmd.CombinedOutput()
		logs.Write(out)
		resp.Stdout = logs.String()
		if err != nil {
			resp.Error = err.Error()
			return resp
		}
		resp.Success = true

	default:
		resp.Error = "unknown command action: " + req.Action
	}
	return resp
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
