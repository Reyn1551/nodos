package protocol

import (
	"encoding/json"
	"time"
)

// AgentVersion is the nodos-agent version this source tree builds. The control plane compares it
// with what each server reports to point out agents that need an update.
const AgentVersion = "1.3.0"

const (
	MsgHeartbeat    = "heartbeat"
	MsgMetricsBatch = "metrics_batch"
	MsgCommandReq   = "cmd_req"
	MsgCommandResp  = "cmd_resp"
)

// Envelope is the shared WebSocket wire format between control plane and nodos-agent.
type Envelope struct {
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	NodeID    string          `json:"node_id,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

// HostSpec describes static hardware and OS metadata discovered by nodos-agent.
type HostSpec struct {
	OS             string `json:"os"`
	Kernel         string `json:"kernel"`
	Arch           string `json:"arch"`
	CPUCores       int    `json:"cpu_cores"`
	CPUModel       string `json:"cpu_model"`
	TotalMemBytes  uint64 `json:"total_mem_bytes"`
	TotalDiskBytes uint64 `json:"total_disk_bytes"`
	PublicIP       string `json:"public_ip,omitempty"`
	PrivateIP      string `json:"private_ip,omitempty"`
}

// HostMetrics carries periodic Linux telemetry from /proc and statfs.
type HostMetrics struct {
	Time           time.Time `json:"time"`
	CPUPct         float64   `json:"cpu_pct"`
	MemUsedBytes   uint64    `json:"mem_used_bytes"`
	MemTotalBytes  uint64    `json:"mem_total_bytes"`
	SwapUsedBytes  uint64    `json:"swap_used_bytes"`
	SwapTotalBytes uint64    `json:"swap_total_bytes"`
	DiskUsedPct    float64   `json:"disk_used_pct"`
	DiskUsedBytes  uint64    `json:"disk_used_bytes"`
	DiskTotalBytes uint64    `json:"disk_total_bytes"`
	NetRxBytes     uint64    `json:"net_rx_bytes"`
	NetTxBytes     uint64    `json:"net_tx_bytes"`
	NetRxBps       float64   `json:"net_rx_bps"`
	NetTxBps       float64   `json:"net_tx_bps"`
	Load1m         float64   `json:"load_1m"`
	Load5m         float64   `json:"load_5m"`
	Load15m        float64   `json:"load_15m"`
	UptimeSec      uint64    `json:"uptime_sec"`
}

// ProcessInfo represents a top host process by CPU/RAM usage.
type ProcessInfo struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	User    string  `json:"user"`
	CPUPct  float64 `json:"cpu_pct"`
	MemMB   float64 `json:"mem_mb"`
	Command string  `json:"command"`
}

// ContainerInfo describes a Docker container observed on the host socket.
type ContainerInfo struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Image     string            `json:"image"`
	State     string            `json:"state"`
	Status    string            `json:"status"`
	Ports     string            `json:"ports"`
	CPUPct    float64           `json:"cpu_pct"`
	MemUsedMB float64           `json:"mem_used_mb"`
	MemLimit  float64           `json:"mem_limit_mb"`
	NetRxBps  float64           `json:"net_rx_bps"`
	NetTxBps  float64           `json:"net_tx_bps"`
	Restarts  int               `json:"restarts"`
	Labels    map[string]string `json:"labels,omitempty"`
	// Security is nil when the agent could not inspect the container (older agents never send it).
	Security *ContainerSecurity `json:"security,omitempty"`
}

// ContainerSecurity holds the runtime settings of a container that decide how far an attacker gets.
type ContainerSecurity struct {
	Privileged  bool     `json:"privileged"`
	DockerSock  bool     `json:"docker_sock"` // the Docker socket is mounted inside
	OOMKilled   bool     `json:"oom_killed"`
	CapAdd      []string `json:"cap_add,omitempty"`
	PublicPorts []int    `json:"public_ports,omitempty"` // host ports published on a non-loopback address
}

// SystemdUnit represents a Linux systemd service status.
type SystemdUnit struct {
	Name        string `json:"name"`
	LoadState   string `json:"load_state"`
	ActiveState string `json:"active_state"`
	SubState    string `json:"sub_state"`
	Description string `json:"description"`
}

// CronJob represents a scheduled cron entry discovered on the host.
type CronJob struct {
	User     string `json:"user"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Source   string `json:"source"`
}

// HeartbeatPayload is sent periodically by nodos-agent to report liveness and module status.
type HeartbeatPayload struct {
	Hostname      string   `json:"hostname"`
	AgentVersion  string   `json:"agent_version"`
	Spec          HostSpec `json:"spec"`
	DockerStatus  string   `json:"docker_status"`
	SystemdStatus string   `json:"systemd_status"`
}

// UpdateStatus summarizes pending OS package updates discovered by nodos-agent.
type UpdateStatus struct {
	Manager         string `json:"manager"` // apt | dnf | yum | unknown
	PendingTotal    int    `json:"pending_total"`
	PendingSecurity int    `json:"pending_security"`
	// SecurityPackages names the packages with a security fix, sorted, at most 300.
	SecurityPackages []string  `json:"security_packages,omitempty"`
	RebootRequired   bool      `json:"reboot_required"`
	CheckedAt        time.Time `json:"checked_at"`
	// ListUpdatedAt is when the package lists were last refreshed from the internet.
	ListUpdatedAt *time.Time `json:"list_updated_at,omitempty"`
	Error         string     `json:"error,omitempty"`
}

// OSUpdateJob describes the latest package update started from Nodos on a host.
type OSUpdateJob struct {
	State      string     `json:"state"` // idle | running | done | failed | interrupted
	Scope      string     `json:"scope,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ExitCode   int        `json:"exit_code"`
	Log        string     `json:"log,omitempty"` // the end of the log
}

// OS update scopes.
const (
	UpdateScopeRefresh  = "refresh"  // only refresh the package lists
	UpdateScopeSecurity = "security" // install packages that have a security fix
	UpdateScopeAll      = "all"      // install every update
)

// ValidUpdateScope reports whether an agent accepts this scope.
func ValidUpdateScope(s string) bool {
	return s == UpdateScopeRefresh || s == UpdateScopeSecurity || s == UpdateScopeAll
}

// ListeningPort is a socket that accepts connections on the host.
type ListeningPort struct {
	Proto   string `json:"proto"` // tcp | udp
	Port    int    `json:"port"`
	Address string `json:"address"`
	Process string `json:"process,omitempty"`
	Public  bool   `json:"public"` // bound to an address other machines can reach
}

// SSHSource aggregates SSH logins from one address.
type SSHSource struct {
	IP     string    `json:"ip"`
	User   string    `json:"user,omitempty"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"last_at"`
}

// SSHKey is a public key that may log in to an account. The key itself stays on the host.
type SSHKey struct {
	User        string `json:"user"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"` // as printed by ssh-keygen -l
	Comment     string `json:"comment,omitempty"`
}

// HostSecurity is a snapshot of how well a host is protected. Every string setting is "unknown"
// when the agent cannot read it, so missing access is never reported as a problem or as safe.
type HostSecurity struct {
	CheckedAt time.Time `json:"checked_at"`

	SSHPort         int    `json:"ssh_port,omitempty"`
	SSHRootLogin    string `json:"ssh_root_login"`    // yes | no | prohibit-password | unknown
	SSHPasswordAuth string `json:"ssh_password_auth"` // yes | no | unknown

	Firewall       string `json:"firewall"` // active | inactive | unknown
	FirewallDetail string `json:"firewall_detail,omitempty"`
	Fail2ban       string `json:"fail2ban"`     // active | inactive | unknown
	AutoUpdates    string `json:"auto_updates"` // active | inactive | unknown

	ListeningPorts []ListeningPort `json:"listening_ports"`

	SSHLogRead     bool        `json:"ssh_log_read"` // false when the login counts below are unavailable
	FailedLogins   int         `json:"failed_logins_24h"`
	FailedSources  []SSHSource `json:"failed_sources,omitempty"`
	AcceptedLogins []SSHSource `json:"accepted_logins,omitempty"`

	SSHKeysRead bool     `json:"ssh_keys_read,omitempty"` // false when the keys below are unavailable
	SSHKeys     []SSHKey `json:"ssh_keys,omitempty"`

	ExtraRootUsers     []string `json:"extra_root_users,omitempty"`     // uid 0 accounts other than root
	EmptyPasswordUsers []string `json:"empty_password_users,omitempty"` // accounts with no password set
	Notes              []string `json:"notes,omitempty"`                // what could not be checked, and why
}

// MetricsBatchPayload carries host, container, systemd, and cron snapshots.
type MetricsBatchPayload struct {
	Host       HostMetrics     `json:"host"`
	Processes  []ProcessInfo   `json:"processes"`
	Containers []ContainerInfo `json:"containers"`
	Systemd    []SystemdUnit   `json:"systemd"`
	CronJobs   []CronJob       `json:"cron_jobs"`
	Updates    *UpdateStatus   `json:"updates,omitempty"`
	Security   *HostSecurity   `json:"security,omitempty"`
}

// CommandRequest is dispatched from the control plane to an agent over WebSocket.
type CommandRequest struct {
	CommandID  string            `json:"command_id"`
	Action     string            `json:"action"`
	Target     string            `json:"target"`
	Args       map[string]string `json:"args,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
}

// CommandResponse carries execution output from nodos-agent back to the control plane.
type CommandResponse struct {
	CommandID string          `json:"command_id"`
	Success   bool            `json:"success"`
	ExitCode  int             `json:"exit_code"`
	Stdout    string          `json:"stdout,omitempty"`
	Stderr    string          `json:"stderr,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// TelemetryIngestPayload is posted by project SDKs (@nodos/sdk, nodos-go, nodos-py).
type TelemetryIngestPayload struct {
	ProjectID   string        `json:"project_id"`
	Environment string        `json:"environment"`
	CommitSHA   string        `json:"commit_sha,omitempty"`
	Branch      string        `json:"branch,omitempty"`
	SentAt      time.Time     `json:"sent_at"`
	Heartbeat   *SDKHeartbeat `json:"heartbeat,omitempty"`
	RouteStats  []RouteStat   `json:"route_stats,omitempty"`
	Errors      []SDKError    `json:"errors,omitempty"`
}

// SDKHeartbeat tracks live process health from inside a connected project.
type SDKHeartbeat struct {
	PID         int     `json:"pid"`
	UptimeSec   int64   `json:"uptime_sec"`
	MemoryRSSMB float64 `json:"memory_rss_mb"`
}

// RouteStat aggregates HTTP endpoint traffic and latency percentiles.
type RouteStat struct {
	Method    string  `json:"method"`
	Route     string  `json:"route"`
	Count     int64   `json:"count"`
	Status2xx int64   `json:"status_2xx"`
	Status4xx int64   `json:"status_4xx"`
	Status5xx int64   `json:"status_5xx"`
	P50Ms     float64 `json:"p50_ms"`
	P95Ms     float64 `json:"p95_ms"`
	P99Ms     float64 `json:"p99_ms"`
}

// SDKError reports grouped application errors or panics.
type SDKError struct {
	Fingerprint string `json:"fingerprint"`
	Message     string `json:"message"`
	Route       string `json:"route"`
	Method      string `json:"method"`
	Count       int64  `json:"count"`
	Stacktrace  string `json:"stacktrace"`
}

// NodosManifest models the mandatory nodos.json file stored in every connected project.
type NodosManifest struct {
	Schema       string                      `json:"$schema,omitempty"`
	Project      ManifestProject             `json:"project"`
	Environments map[string]ManifestEnvEntry `json:"environments"`
}

type ManifestProject struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Owner      string `json:"owner"`
	Repository string `json:"repository"`
}

type ManifestEnvEntry struct {
	VPSNodes     []string           `json:"vps_nodes"`
	Runtime      string             `json:"runtime"`
	ComposePath  string             `json:"compose_path,omitempty"`
	Containers   []string           `json:"containers,omitempty"`
	SystemdUnits []string           `json:"systemd_units,omitempty"`
	Databases    []ManifestDatabase `json:"databases,omitempty"`
	Endpoints    []ManifestEndpoint `json:"endpoints,omitempty"`
	AlertChannel string             `json:"alert_channel,omitempty"`
}

type ManifestDatabase struct {
	Ref        string `json:"ref"`
	Engine     string `json:"engine"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Name       string `json:"name"`
	BackupCron string `json:"backup_cron,omitempty"`
}

type ManifestEndpoint struct {
	URL            string `json:"url"`
	Method         string `json:"method"`
	IntervalSec    int    `json:"interval_sec"`
	ExpectedStatus int    `json:"expected_status"`
}
