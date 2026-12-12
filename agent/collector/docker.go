package collector

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

// DockerCollector interacts directly with /var/run/docker.sock via Go's standard net/http over Unix domain socket.
type DockerCollector struct {
	socketPath string
	client     *http.Client
}

func NewDockerCollector(socketPath string) *DockerCollector {
	if socketPath == "" {
		socketPath = "/var/run/docker.sock"
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &DockerCollector{
		socketPath: socketPath,
		client:     &http.Client{Transport: tr, Timeout: 6 * time.Second},
	}
}

type rawDockerContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

type rawDockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64 `json:"usage"`
		Limit uint64 `json:"limit"`
	} `json:"memory_stats"`
}

func (d *DockerCollector) ListContainers(ctx context.Context) ([]protocol.ContainerInfo, string) {
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, "degraded"
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, "unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "degraded"
	}

	var raw []rawDockerContainer
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, "degraded"
	}

	out := make([]protocol.ContainerInfo, 0, len(raw))
	for _, c := range raw {
		shortID := c.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		name := shortID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		var portParts []string
		for _, p := range c.Ports {
			if p.PublicPort > 0 {
				portParts = append(portParts, fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type))
			} else {
				portParts = append(portParts, fmt.Sprintf("%d/%s", p.PrivatePort, p.Type))
			}
		}
		info := protocol.ContainerInfo{
			ID:     shortID,
			Name:   name,
			Image:  c.Image,
			State:  c.State,
			Status: c.Status,
			Ports:  strings.Join(portParts, ", "),
			Labels: c.Labels,
		}
		if strings.EqualFold(c.State, "running") && len(out) < 25 {
			cpuPct, memMB, limitMB := d.sampleContainerStats(ctx, c.ID)
			info.CPUPct = cpuPct
			info.MemUsedMB = memMB
			info.MemLimit = limitMB
		}
		out = append(out, info)
	}
	return out, "healthy"
}

func (d *DockerCollector) sampleContainerStats(ctx context.Context, id string) (cpuPct, memMB, limitMB float64) {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://docker/containers/%s/stats?stream=false&one-shot=true", id), nil)
	if err != nil {
		return
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var st rawDockerStats
	if json.NewDecoder(resp.Body).Decode(&st) != nil {
		return
	}
	cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
	cpus := float64(st.CPUStats.OnlineCPUs)
	if cpus <= 0 {
		cpus = 1
	}
	if sysDelta > 0 && cpuDelta > 0 {
		cpuPct = round2((cpuDelta / sysDelta) * cpus * 100.0)
	}
	memMB = round2(float64(st.MemoryStats.Usage) / (1024 * 1024))
	limitMB = round2(float64(st.MemoryStats.Limit) / (1024 * 1024))
	return
}

func (d *DockerCollector) ContainerAction(ctx context.Context, id, op string) error {
	if err := security.ValidateContainerID(id); err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	var method, endpoint string
	switch op {
	case "start", "stop", "restart":
		method = http.MethodPost
		endpoint = fmt.Sprintf("http://docker/containers/%s/%s", id, op)
	case "remove":
		method = http.MethodDelete
		endpoint = fmt.Sprintf("http://docker/containers/%s?force=1", id)
	default:
		return fmt.Errorf("unsupported docker op: %s", op)
	}

	req, err := http.NewRequestWithContext(reqCtx, method, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker API %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func (d *DockerCollector) ContainerLogs(ctx context.Context, id, tail string) (string, error) {
	if err := security.ValidateContainerID(id); err != nil {
		return "", err
	}
	if tail == "" {
		tail = "120"
	}
	tailN, err := security.ValidateTailLines(tail)
	if err != nil {
		return "", err
	}
	tail = fmt.Sprintf("%d", tailN)
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		fmt.Sprintf("http://docker/containers/%s/logs?stdout=1&stderr=1&timestamps=1&tail=%s", id, tail), nil)
	if err != nil {
		return "", err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	return stripDockerLogHeaders(raw), nil
}

func stripDockerLogHeaders(raw []byte) string {
	// Docker non-TTY multiplexed stream frames have an 8-byte header: [stream_type, 0, 0, 0, size(4 bytes BE)]
	var out bytes.Buffer
	pos := 0
	for pos+8 <= len(raw) {
		t := raw[pos]
		if (t == 1 || t == 2) && raw[pos+1] == 0 && raw[pos+2] == 0 && raw[pos+3] == 0 {
			sz := int(binary.BigEndian.Uint32(raw[pos+4 : pos+8]))
			pos += 8
			if pos+sz <= len(raw) {
				out.Write(raw[pos : pos+sz])
				pos += sz
				continue
			}
		}
		return string(raw)
	}
	if out.Len() == 0 {
		return string(raw)
	}
	return out.String()
}

func ReadComposeFile(path string) (string, error) {
	clean, err := security.ValidateComposePath(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func ApplyComposeFile(ctx context.Context, path, content string, apply bool) (string, error) {
	clean, err := security.ValidateComposePath(path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(clean, []byte(content), 0o644); err != nil {
		return "", err
	}
	if !apply {
		return "Saved compose file without redeploying.", nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "docker", "compose", "-f", clean, "up", "-d", "--remove-orphans")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, string(out))
	}
	return string(out), nil
}
