import { useState } from 'react'
import {
  Server,
  Activity,
  Cpu,
  AlertTriangle,
  Plus,
  X,
  CheckCircle2,
  ArrowUpRight,
} from 'lucide-react'
import { OverviewStats, PageKey } from '../types'
import {
  DualCapsuleChart,
  LatencyLineChart,
  StackedBarChart,
  StatusBadge,
} from '../components/Charts'
import { apiFetch, formatSpaceNumber, timeAgo } from '../lib/api'

interface OverviewPageProps {
  stats: OverviewStats | null
  range: 'live' | '24h' | '7d'
  onRangeChange: (range: 'live' | '24h' | '7d') => void
  onNavigate: (page: PageKey) => void
  onRefresh: () => void
  onOpenConnectVPS: () => void
}

export function OverviewPage({
  stats,
  range,
  onRangeChange,
  onNavigate,
  onRefresh,
  onOpenConnectVPS,
}: OverviewPageProps) {
  const [compFilter, setCompFilter] = useState<'all' | 'Connected' | 'Degraded' | 'Stale'>('all')
  const [expandedInc, setExpandedInc] = useState<string | null>(null)

  const nodes = stats?.node_summaries || []
  const projects = (stats?.project_summaries || []).filter((p) =>
    compFilter === 'all' ? true : p.compliance_status === compFilter
  )
  const incidents = stats?.recent_incidents || []
  const unlinked = stats?.unlinked_containers || []

  const nodeBars = nodes.slice(0, 6).map((n) => ({
    label: n.name,
    value: n.latest_metrics?.cpu_pct ?? 0,
  }))

  const dualData = nodes.slice(0, 5).map((n) => {
    const memPct =
      n.latest_metrics && n.latest_metrics.mem_total_bytes > 0
        ? (n.latest_metrics.mem_used_bytes / n.latest_metrics.mem_total_bytes) * 100
        : 0
    return {
      label: n.name.slice(0, 8),
      primary: memPct,
      secondary: n.latest_metrics?.disk_used_pct ?? 0,
    }
  })

  const ackIncident = async (id: string) => {
    await apiFetch(`/api/v1/incidents/${id}/ack`, { method: 'POST' })
    onRefresh()
  }

  const resolveIncident = async (id: string) => {
    await apiFetch(`/api/v1/incidents/${id}/resolve`, { method: 'POST' })
    onRefresh()
  }

  return (
    <div className="space-y-8">
      <section className="flex flex-col justify-between gap-4 pt-2 sm:flex-row sm:items-end">
        <div>
          <h1 className="text-3xl font-medium leading-[1.08] tracking-tight text-ink-primary sm:text-5xl">
            Fleet control in{' '}
            <span className="text-ink-display-muted">real-time clarity.</span>
          </h1>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          <button
            onClick={() => onNavigate('projects')}
            className="rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm font-medium text-ink-primary transition hover:bg-hairline"
          >
            Register Project
          </button>
          <button
            onClick={onOpenConnectVPS}
            className="rounded-[14px] bg-vermilion px-5 py-2.5 text-sm font-semibold text-white shadow-glow-vermilion transition hover:brightness-110"
          >
            Connect VPS
          </button>
        </div>
      </section>

      {/* Asymmetric Bento 2/3 + 1/3 Light Ramos Surface */}
      <section className="grid gap-5 lg:grid-cols-3">
        <div className="min-w-0 space-y-6 rounded-[24px] border border-hairline bg-canvas p-4 shadow-card-float sm:rounded-[28px] sm:p-6 lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-lg font-medium text-ink-primary">
                Fleet health and resource pressure
              </h2>
              <p className="text-xs text-ink-secondary">
                Live telemetry across {stats?.nodes_total ?? 0} VPS hosts and {stats?.containers_total ?? 0} containers
              </p>
            </div>
            <div className="flex items-center gap-1 rounded-full bg-surface-tile p-1 text-xs font-medium">
              {(['live', '24h', '7d'] as const).map((rKey) => {
                const active = range === rKey
                const label = rKey === 'live' ? 'Live' : rKey
                return (
                  <button
                    key={rKey}
                    type="button"
                    onClick={() => onRangeChange(rKey)}
                    className={`rounded-full px-3 py-1 transition ${
                      active
                        ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                        : 'text-ink-secondary hover:text-ink-primary'
                    }`}
                  >
                    {label}
                  </button>
                )
              })}
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div className="rounded-[18px] bg-surface-outer p-4">
              <div className="flex items-center gap-2">
                <span className="flex h-7 w-7 items-center justify-center rounded-full bg-emerald/15 text-emerald">
                  <Server className="h-3.5 w-3.5" />
                </span>
                <span className="text-xs text-ink-secondary">Nodes Online</span>
              </div>
              <div className="mt-3 flex items-baseline gap-1.5 tabular-nums-ramos">
                <span className="text-3xl font-semibold">{stats?.nodes_online ?? 0}</span>
                <span className="text-sm text-ink-micro">/ {stats?.nodes_total ?? 0}</span>
              </div>
            </div>

            <div className="rounded-[18px] bg-surface-outer p-4">
              <div className="flex items-center gap-2">
                <span className="flex h-7 w-7 items-center justify-center rounded-full bg-vermilion/15 text-vermilion">
                  <Cpu className="h-3.5 w-3.5" />
                </span>
                <span className="text-xs text-ink-secondary">Avg CPU</span>
              </div>
              <div className="mt-3 flex items-baseline gap-1 tabular-nums-ramos">
                <span className="text-3xl font-semibold">
                  {(stats?.avg_cpu_pct ?? 0).toFixed(1)}
                </span>
                <span className="text-sm text-ink-micro">%</span>
              </div>
            </div>

            <div className="rounded-[18px] bg-surface-outer p-4">
              <div className="flex items-center gap-2">
                <span className="flex h-7 w-7 items-center justify-center rounded-full bg-amber/30 text-dark-base">
                  <Activity className="h-3.5 w-3.5" />
                </span>
                <span className="text-xs text-ink-secondary">API P95</span>
              </div>
              <div className="mt-3 flex items-baseline gap-1 tabular-nums-ramos">
                <span className="text-3xl font-semibold">
                  {Math.round(stats?.avg_p95_ms ?? 0)}
                </span>
                <span className="text-sm text-ink-micro">ms</span>
              </div>
            </div>

            <div className="rounded-[18px] bg-surface-outer p-4">
              <div className="flex items-center gap-2">
                <span className="flex h-7 w-7 items-center justify-center rounded-full bg-violet/15 text-violet">
                  <AlertTriangle className="h-3.5 w-3.5" />
                </span>
                <span className="text-xs text-ink-secondary">API Traffic</span>
              </div>
              <div className="mt-3 flex items-baseline gap-1 tabular-nums-ramos">
                <span className="text-3xl font-semibold">
                  {formatSpaceNumber(stats?.total_rpm ?? 0)}
                </span>
                <span className="text-sm text-ink-micro">rpm</span>
              </div>
            </div>
          </div>

          <div className="grid gap-6 pt-2 md:grid-cols-2">
            <div className="rounded-[20px] border border-hairline p-4">
              <div className="flex items-center justify-between">
                <span className="text-sm font-medium">CPU Load by VPS</span>
                <span className="text-xs text-ink-micro">Percent active</span>
              </div>
              <StackedBarChart items={nodeBars} height={145} />
            </div>

            <div className="rounded-[20px] border border-hairline p-4">
              <div className="mb-2 flex items-center justify-between">
                <span className="text-sm font-medium">Memory vs Disk Pressure</span>
                <span className="text-xs text-ink-micro">Cluster %</span>
              </div>
              <DualCapsuleChart
                items={dualData}
                primaryLabel="RAM Used %"
                secondaryLabel="Disk Used %"
              />
            </div>
          </div>

          <div className="rounded-[20px] border border-hairline p-4">
            <div className="mb-2 flex items-center justify-between">
              <span className="text-sm font-medium">Latency Trend (ms)</span>
              <span className="text-xs text-ink-micro">Synthetic & SDK composite</span>
            </div>
            <LatencyLineChart
              values={stats?.latency_trend_ms || []}
              badgeText={`Err ${(stats?.error_rate_pct ?? 0).toFixed(2)}%`}
              badgeTone={(stats?.error_rate_pct ?? 0) > 0 ? 'error' : 'ok'}
            />
          </div>
        </div>

        {/* 1/3 Right Summary Card (Light Ramos Surface) */}
        <div className="flex flex-col justify-between rounded-[28px] border border-hairline bg-surface-outer p-6 text-ink-primary shadow-card-float">
          <div className="space-y-5">
            <div>
              <h2 className="text-lg font-medium text-ink-primary">Control plane anchor</h2>
              <p className="text-xs text-ink-secondary">
                Mandatory integration gate and active operational alerts
              </p>
            </div>

            <div className="grid grid-cols-2 gap-3">
              <button
                onClick={() => onNavigate('alerts')}
                className="rounded-[18px] border border-hairline bg-canvas p-4 text-left transition hover:border-vermilion/60"
              >
                <div className="text-xs text-ink-secondary">Open Incidents</div>
                <div className="mt-2 text-3xl font-semibold text-vermilion tabular-nums-ramos">
                  {stats?.open_incidents ?? 0}
                </div>
              </button>

              <button
                onClick={() => onNavigate('docker')}
                className="rounded-[18px] border border-hairline bg-canvas p-4 text-left transition hover:border-amber"
              >
                <div className="text-xs text-ink-secondary">Unlinked Containers</div>
                <div className="mt-2 text-3xl font-semibold text-[#9a6700] tabular-nums-ramos">
                  {stats?.unlinked_workloads ?? 0}
                </div>
              </button>
            </div>

            <div className="space-y-2.5">
              <div className="flex items-center justify-between text-xs text-ink-secondary">
                <span>Connected VPS Nodes</span>
                <button
                  onClick={() => onNavigate('vps')}
                  className="inline-flex items-center gap-0.5 font-medium text-ink-primary hover:underline"
                >
                  All nodes <ArrowUpRight className="h-3 w-3" />
                </button>
              </div>

              {nodes.length === 0 ? (
                <div className="rounded-[16px] border border-hairline bg-canvas p-4 text-xs text-ink-secondary">
                  No VPS enrolled yet. Click Connect VPS to install nodos-agent.
                </div>
              ) : (
                nodes.slice(0, 4).map((n) => (
                  <div
                    key={n.id}
                    onClick={() => onNavigate('vps')}
                    className="flex cursor-pointer items-center justify-between rounded-[16px] border border-hairline bg-canvas px-3.5 py-2.5 transition hover:border-ink-micro"
                  >
                    <div>
                      <div className="text-sm font-medium text-ink-primary">{n.name}</div>
                      <div className="font-mono text-[11px] text-ink-micro">
                        {n.spec?.private_ip || n.hostname}
                      </div>
                    </div>
                    <div className="text-right">
                      <span
                        className={`inline-block h-2 w-2 rounded-full ${
                          n.status === 'online' ? 'bg-emerald' : 'bg-vermilion'
                        }`}
                      />
                      <div className="mt-0.5 font-mono text-[11px] text-ink-secondary">
                        {(n.latest_metrics?.cpu_pct ?? 0).toFixed(0)}% CPU
                      </div>
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>

          {unlinked.length > 0 && (
            <div className="mt-5 rounded-[18px] border border-amber bg-amber/20 p-3.5 text-xs text-ink-primary">
              <div className="font-semibold text-ink-primary">
                {unlinked.length} untracked container(s) found
              </div>
              <p className="mt-1 text-ink-secondary">
                Link <span className="font-mono font-medium text-ink-primary">{unlinked[0].name}</span> to a project via nodos.json to enforce monitoring compliance.
              </p>
            </div>
          )}
        </div>
      </section>

      {/* Project Compliance Strip */}
      <section className="rounded-[24px] border border-hairline bg-graph-paper p-4 sm:rounded-[36px] sm:p-8">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h2 className="text-2xl font-medium tracking-tight text-ink-primary">
              Project compliance gate
            </h2>
            <p className="text-sm text-ink-secondary">
              Every production service must maintain an active nodos.json manifest and heartbeat.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 rounded-full bg-surface-tile p-1">
            {(['all', 'Connected', 'Degraded', 'Stale'] as const).map((tab) => (
              <button
                key={tab}
                onClick={() => setCompFilter(tab)}
                className={`rounded-full px-3.5 py-1.5 text-xs font-medium transition ${
                  compFilter === tab
                    ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                    : 'text-ink-secondary hover:text-ink-primary'
                }`}
              >
                {tab === 'all' ? `All (${stats?.projects_total ?? 0})` : tab}
              </button>
            ))}
          </div>
        </div>

        <div className="mt-6 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {projects.length === 0 ? (
            <div className="col-span-full rounded-[24px] border border-hairline bg-canvas p-8 text-center">
              <p className="text-sm text-ink-secondary">
                No projects match this filter yet.
              </p>
              <button
                onClick={() => onNavigate('projects')}
                className="mt-3 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110"
              >
                Create Project & Generate nodos.json
              </button>
            </div>
          ) : (
            projects.map((p) => (
              <div
                key={p.id}
                onClick={() => onNavigate('projects')}
                className="cursor-pointer rounded-[24px] border border-hairline bg-canvas p-5 transition hover:-translate-y-0.5 hover:shadow-card-float"
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="text-base font-semibold text-ink-primary">{p.name}</div>
                    <div className="font-mono text-xs text-ink-micro">{p.slug}</div>
                  </div>
                  <StatusBadge status={p.compliance_status} />
                </div>

                <div className="mt-4 flex flex-wrap items-center gap-2 text-xs text-ink-secondary">
                  <span className="rounded-full bg-surface-tile px-2.5 py-0.5 font-medium">
                    {p.environment}
                  </span>
                  <span className="rounded-full bg-surface-tile px-2.5 py-0.5 font-mono">
                    {p.branch}@{p.active_commit.slice(0, 7) || 'init'}
                  </span>
                </div>

                <div className="mt-3 flex items-center justify-between border-t border-hairline pt-3 text-xs text-ink-micro">
                  <span>Nodes: {p.node_ids?.length || 0}</span>
                  <span>Heartbeat: {timeAgo(p.last_heartbeat_at)}</span>
                </div>
              </div>
            ))
          )}
        </div>
      </section>

      {/* Expandable Incidents Accordion */}
      <section className="rounded-[24px] border border-hairline bg-canvas p-4 sm:rounded-[28px] sm:p-6">
        <div className="flex items-center justify-between">
          <div>
            <h2 className="text-lg font-medium text-ink-primary">Active incidents</h2>
            <p className="text-xs text-ink-secondary">
              Root-cause grouped alerts across infrastructure and API endpoints
            </p>
          </div>
          <button
            onClick={() => onNavigate('alerts')}
            className="text-xs font-semibold text-vermilion hover:underline"
          >
            Manage Alert Rules
          </button>
        </div>

        <div className="mt-4 space-y-2.5">
          {incidents.length === 0 ? (
            <div className="flex items-center gap-2.5 rounded-[18px] bg-surface-outer px-4 py-4 text-sm text-ink-secondary">
              <CheckCircle2 className="h-4 w-4 text-emerald" />
              <span>All monitored VPS nodes, databases, and API endpoints are nominal.</span>
            </div>
          ) : (
            incidents.map((inc) => {
              const isOpen = expandedInc === inc.id
              return (
                <div
                  key={inc.id}
                  className="rounded-[18px] border border-hairline bg-surface-subtle p-4"
                >
                  <div className="flex items-center justify-between gap-3">
                    <div className="flex items-center gap-3">
                      <StatusBadge status={inc.severity} />
                      <div>
                        <div className="text-sm font-semibold text-ink-primary">{inc.title}</div>
                        <div className="text-xs text-ink-micro">
                          {inc.target_name} · {timeAgo(inc.created_at)}
                        </div>
                      </div>
                    </div>
                    <button
                      onClick={() => setExpandedInc(isOpen ? null : inc.id)}
                      className="flex h-8 w-8 items-center justify-center rounded-full border border-hairline bg-canvas text-ink-primary shadow-xs hover:bg-surface-tile"
                    >
                      {isOpen ? <X className="h-4 w-4" /> : <Plus className="h-4 w-4" />}
                    </button>
                  </div>

                  {isOpen && (
                    <div className="mt-3 flex flex-wrap items-center justify-between gap-3 border-t border-hairline pt-3">
                      <p className="text-xs text-ink-secondary">{inc.details}</p>
                      <div className="flex items-center gap-2">
                        <button
                          onClick={() => ackIncident(inc.id)}
                          className="rounded-[10px] bg-surface-tile px-3 py-1.5 text-xs font-medium hover:bg-hairline"
                        >
                          Acknowledge
                        </button>
                        <button
                          onClick={() => resolveIncident(inc.id)}
                          className="rounded-[10px] bg-vermilion px-3 py-1.5 text-xs font-semibold text-white hover:brightness-110"
                        >
                          Mark Resolved
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              )
            })
          )}
        </div>
      </section>
    </div>
  )
}
