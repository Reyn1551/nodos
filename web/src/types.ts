export type PageKey =
  | 'overview'
  | 'inbox'
  | 'security'
  | 'vps'
  | 'projects'
  | 'docker'
  | 'databases'
  | 'apis'
  | 'alerts'
  | 'settings'

export interface User {
  id: string
  email: string
  name: string
  role: string
}

export interface UserSession {
  id: string
  ip_addr: string
  user_agent: string
  created_at: string
  last_seen_at: string
  expires_at: string
  current: boolean
}

export interface HostSpec {
  os: string
  kernel: string
  arch: string
  cpu_cores: number
  cpu_model: string
  total_mem_bytes: number
  total_disk_bytes: number
  public_ip?: string
  private_ip?: string
}

export interface HostMetrics {
  time: string
  cpu_pct: number
  mem_used_bytes: number
  mem_total_bytes: number
  swap_used_bytes: number
  swap_total_bytes: number
  disk_used_pct: number
  disk_used_bytes: number
  disk_total_bytes: number
  net_rx_bps: number
  net_tx_bps: number
  load_1m: number
  load_5m: number
  load_15m: number
  uptime_sec: number
}

export interface ProcessInfo {
  pid: number
  name: string
  user: string
  cpu_pct: number
  mem_mb: number
  command: string
}

export interface SystemdUnit {
  name: string
  load_state: string
  active_state: string
  sub_state: string
  description: string
}

export interface CronJob {
  user: string
  schedule: string
  command: string
  source: string
}

export interface VPSNode {
  id: string
  name: string
  hostname: string
  agent_version: string
  spec: HostSpec
  status: string
  docker_status: string
  systemd_status: string
  latest_metrics?: HostMetrics
  processes?: ProcessInfo[]
  systemd_units?: SystemdUnit[]
  cron_jobs?: CronJob[]
  updates?: UpdateStatus
  security?: HostSecurity
  containers_count: number
  last_seen_at?: string
  created_at: string
}

export type Setting = 'yes' | 'no' | 'active' | 'inactive' | 'unknown' | string

export interface ListeningPort {
  proto: string
  port: number
  address: string
  process?: string
  public: boolean
}

export interface SSHSource {
  ip: string
  user?: string
  count: number
  last_at: string
}

export interface HostSecurity {
  checked_at: string
  ssh_port?: number
  ssh_root_login: Setting
  ssh_password_auth: Setting
  firewall: Setting
  firewall_detail?: string
  fail2ban: Setting
  auto_updates: Setting
  listening_ports: ListeningPort[] | null
  ssh_log_read: boolean
  failed_logins_24h: number
  failed_sources?: SSHSource[]
  accepted_logins?: SSHSource[]
  ssh_keys_read?: boolean
  ssh_keys?: { user: string; type: string; fingerprint: string; comment?: string }[]
  extra_root_users?: string[]
  empty_password_users?: string[]
  notes?: string[]
}

export interface Dismissal {
  key: string
  reason: string
  created_by: string
  created_at: string
  until?: string
}

export interface SecurityFinding {
  id: string
  severity: 'critical' | 'warning' | 'info' | string
  title: string
  detail: string
  fix: string
  key: string
  accepted?: Dismissal
}

export interface HostSecurityView {
  node_id: string
  name: string
  status: string
  agent_version: string
  agent_outdated: boolean
  snapshot?: HostSecurity
  updates?: UpdateStatus
  findings: SecurityFinding[]
}

export interface SecurityEvent {
  id: string
  kind: string
  severity: string
  node_id?: string
  node_name?: string
  title: string
  detail: string
  created_at: string
}

export interface SecurityOverview {
  counts: Record<string, number>
  hosts: HostSecurityView[]
  projects: {
    project_id: string
    name: string
    app_url?: string
    score: number
    last_audit_at?: string
    checks: ProjectAuditCheck[] | null
    passed: number
  }[]
  account: {
    two_factor: boolean
    recovery_codes_left: number
    weak_password: boolean
    sessions: number
    failed_logins_24h: number
  }
  events: SecurityEvent[] | null
  agent_version: string
}

export interface UpdateStatus {
  manager: string
  pending_total: number
  pending_security: number
  security_packages?: string[]
  reboot_required: boolean
  checked_at: string
  /** When the package lists were last refreshed. An old list misses newer updates. */
  list_updated_at?: string
  error?: string
}

export type UpdateScope = 'refresh' | 'security' | 'all'

/** The latest package update that was started from Nodos on a server. */
export interface OSUpdateJob {
  state: 'idle' | 'running' | 'done' | 'failed' | 'interrupted'
  scope?: UpdateScope
  started_at?: string
  finished_at?: string
  exit_code: number
  log?: string
}

export interface NodeMetricPoint {
  time: string
  node_id: string
  cpu_pct: number
  cpu_max_pct: number
  mem_used_bytes: number
  mem_total_bytes: number
  disk_used_pct: number
  net_rx_bps: number
  net_tx_bps: number
  load_1m: number
}

export interface Project {
  id: string
  slug: string
  name: string
  owner: string
  repo_url: string
  branch: string
  active_commit: string
  environment: string
  project_type?: 'vps' | 'static' | string
  node_ids: string[]
  containers: string[]
  systemd_units: string[]
  compose_path?: string
  app_url?: string
  health_score?: number
  last_audit_at?: string
  manifest?: Record<string, unknown>
  ingest_key_prefix: string
  compliance_status: 'Connected' | 'Degraded' | 'Stale' | 'Unregistered' | string
  last_heartbeat_at?: string
  created_at: string
}

export interface ProjectAuditCheck {
  id: string
  category: 'Security' | 'Reliability' | 'Maintenance' | string
  title: string
  status: 'pass' | 'warn' | 'fail'
  detail: string
  fix?: string
  minor?: boolean
  accepted?: boolean
  accepted_reason?: string
}

export interface AuditScorePoint {
  at: string
  score: number
  warn: number
  fail: number
}

export interface ProjectAuditReport {
  score: number
  grade: string
  checked_at: string
  app_url?: string
  summary: {
    pass: number
    warn: number
    fail: number
    accepted?: number
  }
  checks: ProjectAuditCheck[]
}

export interface ContainerRecord {
  id: string
  node_id: string
  node_name?: string
  container_id: string
  name: string
  image: string
  state: string
  status: string
  ports: string
  cpu_pct: number
  mem_used_mb: number
  mem_limit_mb: number
  net_rx_bps: number
  net_tx_bps: number
  restarts: number
  project_id?: string
  security?: {
    privileged: boolean
    docker_sock: boolean
    oom_killed: boolean
    cap_add?: string[]
    public_ports?: number[]
  }
  updated_at: string
}

export interface DatabaseRecord {
  id: string
  name: string
  engine: string
  node_id: string
  node_name?: string
  project_id?: string
  host: string
  port: number
  db_name: string
  username: string
  backup_cron: string
  status: string
  active_conns: number
  max_conns: number
  size_bytes: number
  cache_hit_ratio: number
  last_backup_at?: string
  created_at: string
}

export interface DBBackup {
  id: string
  database_id: string
  status: string
  file_path: string
  storage_target: string
  size_bytes: number
  checksum_sha256: string
  error_msg?: string
  trigger_source?: 'manual' | 'scheduled' | 'pre-restore' | string
  verified?: boolean
  verify_detail?: string
  offsite_status?: string
  created_at: string
}

export interface Deployment {
  id: string
  project_id: string
  environment: string
  commit_sha: string
  previous_commit?: string
  kind?: 'deploy' | 'rollback' | 'auto-rollback' | string
  branch: string
  status: 'running' | 'succeeded' | 'failed' | 'rolled_back' | string
  triggered_by: string
  build_log: string
  created_at: string
  finished_at?: string
}

export interface SecretEntry {
  id: string
  project_id: string
  environment: string
  key_name: string
  masked_value: string
  plain_value?: string
  version: number
  updated_by: string
  updated_at: string
}

export interface APIEndpoint {
  id: string
  project_id: string
  name: string
  url: string
  method: string
  interval_sec: number
  expected_status: number
  status: string
  last_status_code: number
  last_latency_ms: number
  ssl_expires_at?: string
  last_checked_at?: string
  last_error?: string
  paused?: boolean
  uptime?: UptimeSummary
  created_at: string
}

export interface UptimeBucket {
  start: string
  checks: number
  ok: number
  avg_ms: number
  max_ms: number
}

/** Percentages are -1 when nothing was checked in that period. */
export interface UptimeSummary {
  pct_24h: number
  pct_7d: number
  pct_30d: number
  avg_ms_24h: number
  bars: UptimeBucket[]
}

export interface Outage {
  started_at: string
  ended_at?: string
  reason: string
}

export interface APIMetricAggregate {
  route: string
  method: string
  project_id: string
  total_count: number
  err_4xx: number
  err_5xx: number
  avg_p50_ms: number
  max_p95_ms: number
  max_p99_ms: number
}

export interface ErrorGroup {
  id: string
  project_id: string
  environment: string
  fingerprint: string
  message: string
  route: string
  method: string
  count: number
  stacktrace: string
  commit_sha: string
  last_seen_at: string
  resolved_at?: string
}

export interface AlertRule {
  id: string
  name: string
  metric_type: string
  target_id: string
  threshold: number
  duration_sec: number
  cooldown_sec: number
  channel_type: string
  channel_target: string
  channel_target_hint?: string
  uses_default_channel?: boolean
  metric_description?: string
  enabled: boolean
  created_at: string
}

export interface Incident {
  id: string
  rule_id: string
  target_type: string
  target_id: string
  target_name: string
  severity: string
  title: string
  details: string
  status: string
  suppressed_by_node_id?: string
  ack_by?: string
  created_at: string
  resolved_at?: string
}

export interface IncidentTrend {
  days: { date: string; critical: number; warning: number }[]
  top: { rule_id: string; rule_name: string; target_name: string; severity: string; count: number; minutes: number; last_at: string; open: boolean }[]
  total: number
  previous: number
}

export interface MaintenanceWindow {
  id: string
  name: string
  target_type: string
  target_id: string
  starts_at: string
  ends_at: string
  created_by: string
  created_at: string
}

export interface AuditLog {
  id: string
  user_id: string
  user_email: string
  ip_addr: string
  action: string
  resource_type: string
  resource_id: string
  details: string
  created_at: string
}

export interface OverviewStats {
  nodes_total: number
  nodes_online: number
  projects_total: number
  projects_connected: number
  projects_degraded: number
  projects_stale: number
  containers_running: number
  containers_total: number
  unlinked_workloads: number
  databases_total: number
  endpoints_healthy: number
  endpoints_total: number
  open_incidents: number
  avg_cpu_pct: number
  avg_mem_pct: number
  avg_p95_ms: number
  total_rpm: number
  error_rate_pct: number
  latency_trend_ms: number[]
  unlinked_containers: ContainerRecord[]
  recent_incidents: Incident[]
  node_summaries: VPSNode[]
  project_summaries: Project[]
}

export interface InboxItem {
  id: string
  severity: 'critical' | 'warning' | 'info' | string
  category: string
  title: string
  detail?: string
  fix?: string
  page: PageKey | 'account' | string
  target_id?: string
  since?: string
  dismissible?: boolean
}

export interface InboxPayload {
  items: InboxItem[]
  hidden?: InboxItem[]
  counts: Record<string, number>
  summary: {
    nodes_online: number
    nodes_total: number
    projects: number
    open_incidents: number
    backups_ok_24h: number
    backups_failed_24h: number
    databases_total: number
    databases_backed_up_36h: number
  }
}

export interface SettingsView {
  notify: {
    configured: boolean
    source: 'settings' | 'env' | 'none' | string
    channel_type: string
    channel_target_hint?: string
  }
  digest_enabled: boolean
  digest_hour: number
  digest_last_sent?: string
  audit_interval_hours: number
  deploy_auto_rollback: boolean
  deploy_health_timeout_sec: number
  backup_keep: number
  backup_timeout_min: number
  notify_new_login: boolean
  session_hours: number
  audit_log_days: number
  server_timezone: string
  server_time: string
}
