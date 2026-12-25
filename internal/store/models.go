package store

import (
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

type User struct {
	ID            string    `json:"id"`
	Email         string    `json:"email"`
	Name          string    `json:"name"`
	PasswordHash  string    `json:"-"`
	Role          string    `json:"role"`
	TOTPSecretEnc string    `json:"-"`
	TOTPEnabled   bool      `json:"totp_enabled"`
	CreatedAt     time.Time `json:"created_at"`
}

type VPSNode struct {
	ID            string                 `json:"id"`
	Name          string                 `json:"name"`
	Hostname      string                 `json:"hostname"`
	AgentVersion  string                 `json:"agent_version"`
	Spec          protocol.HostSpec      `json:"spec"`
	Status        string                 `json:"status"`
	DockerStatus  string                 `json:"docker_status"`
	SystemdStatus string                 `json:"systemd_status"`
	LatestMetrics *protocol.HostMetrics  `json:"latest_metrics,omitempty"`
	Processes     []protocol.ProcessInfo `json:"processes,omitempty"`
	SystemdUnits  []protocol.SystemdUnit `json:"systemd_units,omitempty"`
	CronJobs      []protocol.CronJob     `json:"cron_jobs,omitempty"`
	Updates       *protocol.UpdateStatus `json:"updates,omitempty"`
	Security      *protocol.HostSecurity `json:"security,omitempty"`
	ContainersCnt int                    `json:"containers_count"`
	LastSeenAt    *time.Time             `json:"last_seen_at,omitempty"`
	CreatedAt     time.Time              `json:"created_at"`
}

type BootstrapToken struct {
	ID        string     `json:"id"`
	NodeName  string     `json:"node_name"`
	CreatedBy string     `json:"created_by"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type NodeMetricPoint struct {
	Time         time.Time `json:"time"`
	NodeID       string    `json:"node_id"`
	CPUPct       float64   `json:"cpu_pct"`
	CPUMaxPct    float64   `json:"cpu_max_pct"`
	MemUsedBytes uint64    `json:"mem_used_bytes"`
	MemTotal     uint64    `json:"mem_total_bytes"`
	DiskUsedPct  float64   `json:"disk_used_pct"`
	NetRxBps     float64   `json:"net_rx_bps"`
	NetTxBps     float64   `json:"net_tx_bps"`
	Load1m       float64   `json:"load_1m"`
}

type Project struct {
	ID               string                  `json:"id"`
	Slug             string                  `json:"slug"`
	Name             string                  `json:"name"`
	Owner            string                  `json:"owner"`
	RepoURL          string                  `json:"repo_url"`
	Branch           string                  `json:"branch"`
	ActiveCommit     string                  `json:"active_commit"`
	Environment      string                  `json:"environment"`
	ProjectType      string                  `json:"project_type"`
	NodeIDs          []string                `json:"node_ids"`
	Containers       []string                `json:"containers"`
	SystemdUnits     []string                `json:"systemd_units"`
	ComposePath      string                  `json:"compose_path,omitempty"`
	AppURL           string                  `json:"app_url,omitempty"`
	HealthScore      int                     `json:"health_score"`
	LastAuditJSON    string                  `json:"-"`
	LastAuditAt      *time.Time              `json:"last_audit_at,omitempty"`
	Manifest         *protocol.NodosManifest `json:"manifest,omitempty"`
	IngestKeyPrefix  string                  `json:"ingest_key_prefix"`
	ComplianceStatus string                  `json:"compliance_status"`
	LastHeartbeatAt  *time.Time              `json:"last_heartbeat_at,omitempty"`
	CreatedAt        time.Time               `json:"created_at"`
}

type ContainerRecord struct {
	ID          string    `json:"id"`
	NodeID      string    `json:"node_id"`
	NodeName    string    `json:"node_name,omitempty"`
	ContainerID string    `json:"container_id"`
	Name        string    `json:"name"`
	Image       string    `json:"image"`
	State       string    `json:"state"`
	Status      string    `json:"status"`
	Ports       string    `json:"ports"`
	CPUPct      float64   `json:"cpu_pct"`
	MemUsedMB   float64   `json:"mem_used_mb"`
	MemLimitMB  float64   `json:"mem_limit_mb"`
	NetRxBps    float64   `json:"net_rx_bps"`
	NetTxBps    float64   `json:"net_tx_bps"`
	Restarts    int       `json:"restarts"`
	ProjectID   string    `json:"project_id,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`

	Security *protocol.ContainerSecurity `json:"security,omitempty"`
}

type DatabaseRecord struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Engine        string     `json:"engine"`
	NodeID        string     `json:"node_id"`
	NodeName      string     `json:"node_name,omitempty"`
	ProjectID     string     `json:"project_id,omitempty"`
	Host          string     `json:"host"`
	Port          int        `json:"port"`
	DBName        string     `json:"db_name"`
	Username      string     `json:"username"`
	EncryptedDSN  string     `json:"-"`
	BackupCron    string     `json:"backup_cron"`
	Status        string     `json:"status"`
	ActiveConns   int        `json:"active_conns"`
	MaxConns      int        `json:"max_conns"`
	SizeBytes     int64      `json:"size_bytes"`
	CacheHitRatio float64    `json:"cache_hit_ratio"`
	LastBackupAt  *time.Time `json:"last_backup_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type DBBackup struct {
	ID             string    `json:"id"`
	DatabaseID     string    `json:"database_id"`
	Status         string    `json:"status"`
	FilePath       string    `json:"file_path"`
	StorageTarget  string    `json:"storage_target"`
	SizeBytes      int64     `json:"size_bytes"`
	ChecksumSHA256 string    `json:"checksum_sha256"`
	ErrorMsg       string    `json:"error_msg,omitempty"`
	TriggerSource  string    `json:"trigger_source"` // manual | scheduled | pre-restore
	Verified       bool      `json:"verified"`
	VerifyDetail   string    `json:"verify_detail,omitempty"`
	OffsiteStatus  string    `json:"offsite_status,omitempty"` // "" (not configured) | uploaded | failed: ...
	CreatedAt      time.Time `json:"created_at"`
}

type Deployment struct {
	ID             string     `json:"id"`
	ProjectID      string     `json:"project_id"`
	Environment    string     `json:"environment"`
	Kind           string     `json:"kind"` // deploy | rollback | auto-rollback
	CommitSHA      string     `json:"commit_sha"`
	PreviousCommit string     `json:"previous_commit,omitempty"`
	Branch         string     `json:"branch"`
	Status         string     `json:"status"` // running | succeeded | failed | rolled_back`
	TriggeredBy    string     `json:"triggered_by"`
	BuildLog       string     `json:"build_log"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

type SecretEntry struct {
	ID             string    `json:"id"`
	ProjectID      string    `json:"project_id"`
	Environment    string    `json:"environment"`
	KeyName        string    `json:"key_name"`
	MaskedValue    string    `json:"masked_value"`
	PlainValue     string    `json:"plain_value,omitempty"`
	EncryptedValue string    `json:"-"`
	Version        int       `json:"version"`
	UpdatedBy      string    `json:"updated_by"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type APIEndpoint struct {
	ID             string     `json:"id"`
	ProjectID      string     `json:"project_id"`
	Name           string     `json:"name"`
	URL            string     `json:"url"`
	Method         string     `json:"method"`
	IntervalSec    int        `json:"interval_sec"`
	ExpectedStatus int        `json:"expected_status"`
	Status         string     `json:"status"`
	LastStatusCode int        `json:"last_status_code"`
	LastLatencyMs  float64    `json:"last_latency_ms"`
	SSLExpiresAt   *time.Time `json:"ssl_expires_at,omitempty"`
	LastCheckedAt  *time.Time `json:"last_checked_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	Paused         bool       `json:"paused"`
	CreatedAt      time.Time  `json:"created_at"`

	Uptime *UptimeSummary `json:"uptime,omitempty"`
}

type APIMetricAggregate struct {
	Route      string  `json:"route"`
	Method     string  `json:"method"`
	ProjectID  string  `json:"project_id"`
	TotalCount int64   `json:"total_count"`
	Err4xx     int64   `json:"err_4xx"`
	Err5xx     int64   `json:"err_5xx"`
	AvgP50Ms   float64 `json:"avg_p50_ms"`
	MaxP95Ms   float64 `json:"max_p95_ms"`
	MaxP99Ms   float64 `json:"max_p99_ms"`
}

type ErrorGroup struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Environment string    `json:"environment"`
	Fingerprint string    `json:"fingerprint"`
	Message     string    `json:"message"`
	Route       string    `json:"route"`
	Method      string    `json:"method"`
	Count       int64     `json:"count"`
	Stacktrace  string    `json:"stacktrace"`
	CommitSHA   string    `json:"commit_sha"`
	LastSeenAt  time.Time `json:"last_seen_at"`

	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

type AlertRule struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	MetricType    string    `json:"metric_type"`
	TargetID      string    `json:"target_id"`
	Threshold     float64   `json:"threshold"`
	DurationSec   int       `json:"duration_sec"`
	CooldownSec   int       `json:"cooldown_sec"`
	ChannelType   string    `json:"channel_type"`
	ChannelTarget string    `json:"channel_target"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
}

type Incident struct {
	ID               string     `json:"id"`
	RuleID           string     `json:"rule_id"`
	TargetType       string     `json:"target_type"`
	TargetID         string     `json:"target_id"`
	TargetName       string     `json:"target_name"`
	Severity         string     `json:"severity"`
	Title            string     `json:"title"`
	Details          string     `json:"details"`
	Status           string     `json:"status"`
	SuppressedByNode string     `json:"suppressed_by_node_id,omitempty"`
	AckBy            string     `json:"ack_by,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
}

type MaintenanceWindow struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
}

type AuditLog struct {
	ID           string    `json:"id"`
	UserID       string    `json:"user_id"`
	UserEmail    string    `json:"user_email"`
	IPAddr       string    `json:"ip_addr"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Details      string    `json:"details"`
	CreatedAt    time.Time `json:"created_at"`
}

type OverviewStats struct {
	NodesTotal         int               `json:"nodes_total"`
	NodesOnline        int               `json:"nodes_online"`
	ProjectsTotal      int               `json:"projects_total"`
	ProjectsConnected  int               `json:"projects_connected"`
	ProjectsDegraded   int               `json:"projects_degraded"`
	ProjectsStale      int               `json:"projects_stale"`
	ContainersRunning  int               `json:"containers_running"`
	ContainersTotal    int               `json:"containers_total"`
	UnlinkedWorkloads  int               `json:"unlinked_workloads"`
	DatabasesTotal     int               `json:"databases_total"`
	EndpointsHealthy   int               `json:"endpoints_healthy"`
	EndpointsTotal     int               `json:"endpoints_total"`
	OpenIncidents      int               `json:"open_incidents"`
	AvgCPUPct          float64           `json:"avg_cpu_pct"`
	AvgMemPct          float64           `json:"avg_mem_pct"`
	AvgP95Ms           float64           `json:"avg_p95_ms"`
	TotalRPM           int64             `json:"total_rpm"`
	ErrorRatePct       float64           `json:"error_rate_pct"`
	LatencyTrendMs     []float64         `json:"latency_trend_ms"`
	UnlinkedContainers []ContainerRecord `json:"unlinked_containers"`
	RecentIncidents    []Incident        `json:"recent_incidents"`
	NodeSummaries      []VPSNode         `json:"node_summaries"`
	ProjectSummaries   []Project         `json:"project_summaries"`
}
