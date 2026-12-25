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
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

// DockerCollector interacts directly with /var/run/docker.sock via Go's standard net/http over Unix domain socket.
type DockerCollector struct {
	socketPath string
	client     *http.Client

	mu   sync.Mutex
	prev map[string]containerSample // last usage counters per container, for rates
}

type containerSample struct {
	at               time.Time
	cpu, system      uint64
	rxBytes, txBytes uint64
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
		prev:       map[string]containerSample{},
	}
}

type rawDockerContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
	Ports  []rawDockerPort   `json:"Ports"`
}

type rawDockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
}

type rawDockerInspect struct {
	RestartCount int `json:"RestartCount"`
	State        struct {
		OOMKilled bool `json:"OOMKilled"`
	} `json:"State"`
	HostConfig struct {
		Memory     int64    `json:"Memory"`
		Privileged bool     `json:"Privileged"`
		CapAdd     []string `json:"CapAdd"`
	} `json:"HostConfig"`
	Mounts []struct {
		Source string `json:"Source"`
	} `json:"Mounts"`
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
	seen := make(map[string]bool, len(raw))
	for _, c := range raw {
		shortID := c.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		name := shortID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		ports, publicPorts := describePorts(c.Ports)
		info := protocol.ContainerInfo{
			ID:     shortID,
			Name:   name,
			Image:  c.Image,
			State:  c.State,
			Status: c.Status,
			Ports:  ports,
			Labels: c.Labels,
		}
		if len(out) < maxInspectedContainers {
			if ins, ok := d.inspectContainer(ctx, c.ID); ok {
				info.Restarts = ins.RestartCount
				info.MemLimit = round2(float64(ins.HostConfig.Memory) / (1024 * 1024)) // 0 = no limit
				info.Security = &protocol.ContainerSecurity{
					Privileged:  ins.HostConfig.Privileged,
					OOMKilled:   ins.State.OOMKilled,
					CapAdd:      ins.HostConfig.CapAdd,
					PublicPorts: publicPorts,
				}
				for _, m := range ins.Mounts {
					if strings.HasSuffix(m.Source, "/docker.sock") {
						info.Security.DockerSock = true
					}
				}
			}
		}
		if strings.EqualFold(c.State, "running") && len(out) < 25 {
			d.sampleContainerStats(ctx, c.ID, &info)
		}
		seen[c.ID] = true
		out = append(out, info)
	}
	d.mu.Lock()
	for id := range d.prev {
		if !seen[id] {
			delete(d.prev, id)
		}
	}
	d.mu.Unlock()
	return out, "healthy"
}

const maxInspectedContainers = 60

type rawDockerPort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

// describePorts renders published ports with the address they listen on, and returns the host ports
// other machines can reach. Docker lists IPv4 and IPv6 bindings separately; they become one entry.
func describePorts(ports []rawDockerPort) (text string, public []int) {
	var parts []string
	seen := map[string]bool{}
	seenPublic := map[int]bool{}
	for _, p := range ports {
		part := fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
		if p.PublicPort > 0 {
			part = fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			ip, err := netip.ParseAddr(p.IP)
			switch {
			case err != nil || ip.IsUnspecified():
				if !seenPublic[p.PublicPort] {
					seenPublic[p.PublicPort] = true
					public = append(public, p.PublicPort)
				}
			case ip.IsLoopback():
				part = "127.0.0.1:" + part
			default:
				part = p.IP + ":" + part
				if !ip.IsPrivate() && !seenPublic[p.PublicPort] {
					seenPublic[p.PublicPort] = true
					public = append(public, p.PublicPort)
				}
			}
		}
		if !seen[part] {
			seen[part] = true
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", "), public
}

func (d *DockerCollector) getJSON(ctx context.Context, path string, dst any) bool {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return false
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 400 && json.NewDecoder(resp.Body).Decode(dst) == nil
}

func (d *DockerCollector) inspectContainer(ctx context.Context, id string) (rawDockerInspect, bool) {
	var ins rawDockerInspect
	ok := d.getJSON(ctx, "/containers/"+id+"/json", &ins)
	return ins, ok
}

// sampleContainerStats fills in CPU, memory and network usage. One-shot stats carry no previous
// sample, so CPU and network rates are measured against the counters of the last call; the first
// call for a container reports 0.
func (d *DockerCollector) sampleContainerStats(ctx context.Context, id string, info *protocol.ContainerInfo) {
	var st rawDockerStats
	if !d.getJSON(ctx, "/containers/"+id+"/stats?stream=false&one-shot=true", &st) {
		return
	}
	cur := containerSample{at: time.Now(), cpu: st.CPUStats.CPUUsage.TotalUsage, system: st.CPUStats.SystemCPUUsage}
	for _, n := range st.Networks {
		cur.rxBytes += n.RxBytes
		cur.txBytes += n.TxBytes
	}
	d.mu.Lock()
	prev, ok := d.prev[id]
	d.prev[id] = cur
	d.mu.Unlock()

	// Page cache counts as usage in cgroups but is freed on demand, so `docker stats` subtracts it too.
	used := st.MemoryStats.Usage
	for _, key := range []string{"inactive_file", "total_inactive_file"} {
		if cache := st.MemoryStats.Stats[key]; cache > 0 && cache < used {
			used -= cache
			break
		}
	}
	info.MemUsedMB = round2(float64(used) / (1024 * 1024))
	if !ok {
		return
	}
	if cur.cpu > prev.cpu && cur.system > prev.system {
		info.CPUPct = round2(float64(cur.cpu-prev.cpu) / float64(cur.system-prev.system) * float64(max(st.CPUStats.OnlineCPUs, 1)) * 100)
	}
	if secs := cur.at.Sub(prev.at).Seconds(); secs > 0 {
		if cur.rxBytes >= prev.rxBytes {
			info.NetRxBps = round2(float64(cur.rxBytes-prev.rxBytes) / secs)
		}
		if cur.txBytes >= prev.txBytes {
			info.NetTxBps = round2(float64(cur.txBytes-prev.txBytes) / secs)
		}
	}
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
