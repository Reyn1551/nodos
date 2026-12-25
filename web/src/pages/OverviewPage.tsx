import { useMemo, useState } from 'react'
import { ArrowRight, CheckCircle2 } from 'lucide-react'
import { OverviewStats, SecurityOverview } from '../types'
import { Meter, StatusBadge, TimeChart } from '../components/Charts'
import { btnPrimary, btnSecondary, cardCls, Notice, pillCls, Segmented, SeverityPill, Steps } from '../components/ui'
import { apiFetch, formatSpaceNumber, timeAgo } from '../lib/api'
import { hrefFor, navigate } from '../lib/route'

type Range = 'live' | '24h' | '7d'

interface OverviewPageProps {
  stats: OverviewStats | null
  security: SecurityOverview | null
  range: Range
  onRangeChange: (range: Range) => void
  onRefresh: () => void
  onOpenConnectVPS: () => void
}

const RANGES: { value: Range; label: string }[] = [
  { value: 'live', label: 'Live' },
  { value: '24h', label: '24 hours' },
  { value: '7d', label: '7 days' },
]

export function OverviewPage({ stats, security, range, onRangeChange, onRefresh, onOpenConnectVPS }: OverviewPageProps) {
  const [filter, setFilter] = useState<'all' | 'Connected' | 'Degraded' | 'Stale'>('all')
  const [error, setError] = useState('')
  const trend = useMemo(() => (stats?.latency_trend_ms || []).map((v, t) => ({ t, v })), [stats])
  if (!stats) return null

  const nodes = stats.node_summaries || []
  const allProjects = stats.project_summaries || []
  const projects = allProjects.filter((p) => filter === 'all' || p.compliance_status === filter)
  const incidents = stats.recent_incidents || []
  const crit = security?.counts?.critical || 0
  const warn = security?.counts?.warning || 0

  const act = async (id: string, op: 'ack' | 'resolve') => {
    setError('')
    try {
      await apiFetch(`/api/v1/incidents/${id}/${op}`, { method: 'POST' })
      onRefresh()
    } catch (err: any) {
      setError(err.message)
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight sm:text-4xl">Overview</h1>
          <p className="text-sm text-ink-secondary">
            {stats.nodes_total} {stats.nodes_total === 1 ? 'server' : 'servers'}, {stats.projects_total} {stats.projects_total === 1 ? 'project' : 'projects'}, {stats.containers_running} of {stats.containers_total} containers running
          </p>
        </div>
        <Segmented label="Period for the numbers" options={RANGES} value={range} onChange={onRangeChange} />
      </div>

      <div className="grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-8">
        <Tile label="Servers online" value={`${stats.nodes_online}/${stats.nodes_total}`} tone={stats.nodes_online < stats.nodes_total ? 'bad' : 'plain'} href={hrefFor('vps')} />
        <Tile label="Open incidents" value={String(stats.open_incidents)} tone={stats.open_incidents > 0 ? 'bad' : 'plain'} href={hrefFor('alerts')} />
        <Tile label="Security findings" value={String(crit + warn)} sub={crit > 0 ? `${crit} critical` : undefined} tone={crit > 0 ? 'bad' : warn > 0 ? 'warn' : 'plain'} href={hrefFor('security')} />
        <Tile label="Checks up" value={`${stats.endpoints_healthy}/${stats.endpoints_total}`} tone={stats.endpoints_healthy < stats.endpoints_total ? 'bad' : 'plain'} href={hrefFor('apis')} />
        <Tile label="Average CPU" value={`${stats.avg_cpu_pct.toFixed(0)}%`} href={hrefFor('vps')} />
        <Tile label="Average memory" value={`${stats.avg_mem_pct.toFixed(0)}%`} href={hrefFor('vps')} />
        <Tile label="API p95" value={`${formatSpaceNumber(stats.avg_p95_ms)} ms`} href={hrefFor('apis')} />
        <Tile label="API errors" value={`${stats.error_rate_pct.toFixed(2)}%`} sub={`${formatSpaceNumber(stats.total_rpm)} rpm`} tone={stats.error_rate_pct >= 5 ? 'bad' : stats.error_rate_pct > 0 ? 'warn' : 'plain'} href={hrefFor('apis')} />
      </div>

      <section className={cardCls} aria-labelledby="inc-h">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="inc-h" className="text-lg font-medium">
            Open incidents
          </h2>
          <a href={hrefFor('alerts')} className="inline-flex min-h-11 items-center text-sm font-semibold text-accent hover:underline">
            Alert rules
          </a>
        </div>
        {error && <Notice tone="error">{error}</Notice>}
        {incidents.length === 0 ? (
          <p className="mt-2 flex items-center gap-2.5 rounded-[14px] bg-surface-outer px-4 py-3 text-sm text-ink-secondary">
            <CheckCircle2 className="h-4 w-4 shrink-0 text-ok" aria-hidden="true" /> No alert is firing.
          </p>
        ) : (
          <ul className="mt-2 space-y-2">
            {incidents.map((inc) => (
              <li key={inc.id} className="flex flex-wrap items-center gap-3 rounded-[14px] bg-surface-outer px-4 py-3">
                <SeverityPill severity={inc.severity} />
                <div className="min-w-0 flex-1 basis-60">
                  <p className="break-words text-sm font-semibold">{inc.title}</p>
                  <p className="break-words text-sm text-ink-secondary"><Steps text={inc.details} /></p>
                  <p className="text-xs text-ink-secondary">
                    {inc.target_name}, {timeAgo(inc.created_at)}
                    {inc.ack_by && `, seen by ${inc.ack_by}`}
                  </p>
                </div>
                <div className="flex gap-2">
                  {!inc.ack_by && inc.status !== 'acknowledged' && (
                    <button onClick={() => void act(inc.id, 'ack')} className={btnSecondary}>
                      I am on it
                    </button>
                  )}
                  <button onClick={() => void act(inc.id, 'resolve')} className={btnSecondary}>
                    Resolve
                  </button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <section className={cardCls} aria-labelledby="srv-h">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 id="srv-h" className="text-lg font-medium">
              Servers
            </h2>
            <button onClick={onOpenConnectVPS} className={btnSecondary}>
              Connect VPS
            </button>
          </div>
          {nodes.length === 0 ? (
            <p className="mt-3 text-sm text-ink-secondary">No server is connected yet.</p>
          ) : (
            <ul className="mt-2 divide-y divide-hairline">
              {nodes.map((n) => {
                const m = n.latest_metrics
                const off = n.status !== 'online'
                return (
                  <li key={n.id}>
                    <a href={hrefFor('vps', n.id)} className="grid grid-cols-1 items-center gap-x-4 gap-y-2 rounded-[12px] py-3 transition hover:bg-surface-outer sm:grid-cols-[minmax(0,1.2fr)_repeat(3,minmax(0,1fr))] sm:px-2">
                      <span className="flex min-w-0 items-center justify-between gap-2 sm:block">
                        <span className="block truncate text-sm font-semibold">{n.name}</span>
                        {off ? <StatusBadge status={n.status} /> : <span className="text-xs text-ink-secondary">{n.containers_count === 1 ? '1 container' : `${n.containers_count} containers`}</span>}
                      </span>
                      <Meter label="CPU" pct={m?.cpu_pct || 0} />
                      <Meter label="Memory" pct={m && m.mem_total_bytes > 0 ? (m.mem_used_bytes / m.mem_total_bytes) * 100 : 0} />
                      <Meter label="Disk" pct={m?.disk_used_pct || 0} />
                    </a>
                  </li>
                )
              })}
            </ul>
          )}
        </section>

        <section className={`${cardCls} space-y-4`}>
          <TimeChart
            title="Response time of your APIs"
            points={trend}
            format={(v) => `${Math.round(v)} ms`}
            xLabel={(_, i) => (i === trend.length - 1 ? 'latest' : i === 0 ? 'oldest' : `sample ${i + 1} of ${trend.length}`)}
            emptyText="Add a check on the APIs page, or connect an SDK, to see response times here."
          />
          {(stats.unlinked_workloads || 0) > 0 && (
            <Notice
              tone="info"
              action={
                <a href={hrefFor('docker')} className={btnSecondary}>
                  Link them
                </a>
              }
            >
              {stats.unlinked_workloads} {stats.unlinked_workloads === 1 ? 'container belongs' : 'containers belong'} to no project, so audits do not cover {stats.unlinked_workloads === 1 ? 'it' : 'them'}.
            </Notice>
          )}
        </section>
      </div>

      <section className={cardCls} aria-labelledby="prj-h">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="prj-h" className="text-lg font-medium">
            Projects
          </h2>
          {allProjects.length > 0 && (
            <Segmented
              label="Project status"
              value={filter}
              onChange={setFilter}
              options={(['all', 'Connected', 'Degraded', 'Stale'] as const).map((k) => ({
                value: k,
                label: `${k === 'all' ? 'All' : k} (${k === 'all' ? allProjects.length : allProjects.filter((p) => p.compliance_status === k).length})`,
              }))}
            />
          )}
        </div>
        {projects.length === 0 ? (
          <div className="mt-3 space-y-3 text-sm text-ink-secondary">
            <p>{allProjects.length === 0 ? 'No project yet. Register one to audit, deploy and monitor it.' : 'No project has this status.'}</p>
            {allProjects.length === 0 && (
              <button onClick={() => navigate('projects')} className={btnPrimary}>
                Register a project
              </button>
            )}
          </div>
        ) : (
          <ul className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {projects.map((p) => (
              <li key={p.id}>
                <a href={hrefFor('projects', p.id)} className="flex h-full flex-col gap-3 rounded-[18px] border border-hairline p-4 transition hover:border-ink-micro hover:shadow-card-float">
                  <span className="flex items-start justify-between gap-2">
                    <span className="min-w-0 break-words font-semibold">{p.name}</span>
                    <StatusBadge status={p.compliance_status} />
                  </span>
                  <span className="mt-auto flex flex-wrap items-center gap-2 text-xs text-ink-secondary">
                    <span className={pillCls}>{p.environment}</span>
                    {p.last_audit_at && <span className={pillCls}>Score {p.health_score ?? 0}</span>}
                    <span className="ml-auto inline-flex items-center gap-1">
                      seen {timeAgo(p.last_heartbeat_at)} <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                    </span>
                  </span>
                </a>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

function Tile({ label, value, sub, tone = 'plain', href }: { label: string; value: string; sub?: string; tone?: 'plain' | 'warn' | 'bad'; href: string }) {
  const box = tone === 'bad' ? 'border-danger-line bg-danger-soft' : tone === 'warn' ? 'border-warn-line bg-warn-soft' : 'border-hairline bg-surface-outer'
  return (
    <a href={href} className={`flex min-h-24 min-w-0 flex-col gap-1 rounded-[16px] border p-3.5 transition hover:border-ink-micro ${box}`}>
      <span className="text-xs font-medium text-ink-secondary">{label}</span>
      <span>
        <span className="block break-words text-2xl font-semibold tabular-nums tracking-tight">{value}</span>
        {sub && <span className="text-xs text-ink-secondary">{sub}</span>}
      </span>
    </a>
  )
}
