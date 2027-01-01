import { useCallback, useEffect, useMemo, useState } from 'react'
import { PowerOff, RefreshCw, Server, Trash2 } from 'lucide-react'
import { NodeMetricPoint, ProcessInfo, SecurityOverview, VPSNode } from '../types'
import { apiFetch, formatBytes, formatDuration, timeAgo } from '../lib/api'
import { navigate } from '../lib/route'
import { Meter, StatusBadge, TimeChart } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'
import { HostSecurity } from '../components/HostSecurity'
import { TerminalPanel } from '../components/TerminalPanel'
import { btnDanger, btnPrimary, btnSecondary, cardCls, Field, inputCls, Modal, Notice, PageHeader, Segmented, Spinner, Tone } from '../components/ui'

interface VpsFleetPageProps {
  nodes: VPSNode[]
  security: SecurityOverview | null
  selected: string
  tab: string
  canManage: boolean
  onRefresh: () => Promise<void>
  onOpenConnectVPS: () => void
}

const TABS = [
  { value: 'metrics', label: 'Metrics' },
  { value: 'security', label: 'Security' },
  { value: 'processes', label: 'Processes' },
  { value: 'services', label: 'Services and cron' },
  { value: 'terminal', label: 'Terminal' },
] as const
type Tab = (typeof TABS)[number]['value']

type Range = '1h' | '24h' | '7d'
const RANGES: { value: Range; label: string }[] = [
  { value: '1h', label: '1 hour' },
  { value: '24h', label: '24 hours' },
  { value: '7d', label: '7 days' },
]

export function memPct(n?: VPSNode | null): number {
  const m = n?.latest_metrics
  return m && m.mem_total_bytes > 0 ? (m.mem_used_bytes / m.mem_total_bytes) * 100 : 0
}

export function VpsFleetPage({ nodes, security, selected, tab: rawTab, canManage, onRefresh, onOpenConnectVPS }: VpsFleetPageProps) {
  const tab: Tab = TABS.find((t) => t.value === rawTab)?.value || 'metrics'
  const selectedId = nodes.some((n) => n.id === selected) ? selected : nodes[0]?.id || ''
  const [detail, setDetail] = useState<VPSNode | null>(null)
  const [metrics, setMetrics] = useState<NodeMetricPoint[]>([])
  const [range, setRange] = useState<Range>('1h')
  const [loadErr, setLoadErr] = useState('')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [termOut, setTermOut] = useState('')
  const [termBusy, setTermBusy] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [stopTarget, setStopTarget] = useState<ProcessInfo | null>(null)

  // Requests can overlap when the server or range is switched, so an answer for the old choice is dropped.
  useEffect(() => {
    setMsg(null)
    setTermOut('')
  }, [selectedId])

  const loadDetail = useCallback(async () => {
    if (!selectedId) return null
    return (await apiFetch<{ node: VPSNode }>(`/api/v1/nodes/${selectedId}`)).node
  }, [selectedId])

  useEffect(() => {
    if (!selectedId) {
      setDetail(null)
      return
    }
    let active = true
    const load = async () => {
      if (document.hidden) return
      try {
        const node = await loadDetail()
        if (!active) return
        setDetail(node)
        setLoadErr('')
      } catch (err: any) {
        if (active) setLoadErr(err.message)
      }
    }
    void load()
    const timer = setInterval(load, 5000)
    return () => {
      active = false
      clearInterval(timer)
    }
  }, [selectedId, loadDetail])

  useEffect(() => {
    if (!selectedId || tab !== 'metrics') return
    let active = true
    const load = () => {
      if (document.hidden) return
      apiFetch<{ items: NodeMetricPoint[] }>(`/api/v1/nodes/${selectedId}/metrics?range=${range}`)
        .then((res) => active && setMetrics(res.items || []))
        .catch(() => {}) // the detail poll above already reports a lost connection
    }
    load()
    const timer = setInterval(load, range === '1h' ? 10000 : 60000)
    return () => {
      active = false
      clearInterval(timer)
    }
  }, [selectedId, tab, range])

  const node = detail?.id === selectedId ? detail : nodes.find((n) => n.id === selectedId) || null
  const host = security?.hosts.find((h) => h.node_id === selectedId)
  const openFindings = (host?.findings || []).filter((f) => !f.accepted && f.severity !== 'info').length

  const command = (body: object) => apiFetch<{ success?: boolean; stdout: string; error?: string }>(`/api/v1/nodes/${selectedId}/command`, { method: 'POST', body: JSON.stringify(body) })

  const runShell = async (cmd: string) => {
    setTermBusy(true)
    let out: string
    try {
      const res = await command({ action: 'shell_exec', target: cmd })
      out = res.stdout || res.error || ''
    } catch (err: any) {
      out = `Error: ${err.message}`
    }
    setTermOut((prev) => `${prev ? prev + '\n' : ''}$ ${cmd}\n${out}`)
    setTermBusy(false)
  }

  const runService = async (unit: string, op: 'restart' | 'logs') => {
    setMsg({ tone: 'info', text: op === 'logs' ? `Reading the log of ${unit}` : `Restarting ${unit}` })
    try {
      const res = await command({ action: op === 'logs' ? 'systemd_logs' : 'systemd_action', target: unit, args: { op, lines: '80' } })
      if (op === 'logs' || res.error) {
        setTermOut(`# ${op} ${unit}\n${res.stdout || res.error}`)
        setMsg(res.error ? { tone: 'error', text: `${unit}: ${res.error}` } : null)
        if (op === 'logs') navigate('vps', selectedId, 'terminal')
      } else {
        setMsg({ tone: 'ok', text: `${unit} was restarted.` })
      }
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="VPS"
        count={nodes.length}
        actions={
          <>
            <button onClick={() => void onRefresh()} className={btnSecondary}>
              <RefreshCw className="h-4 w-4" aria-hidden="true" /> Refresh
            </button>
            <button onClick={onOpenConnectVPS} className={btnPrimary}>
              Connect VPS
            </button>
          </>
        }
      >
        Load, security, processes, services and a shell for every server.
      </PageHeader>

      {nodes.length === 0 && (
        <div className="rounded-[24px] border border-hairline bg-graph-paper p-8 text-center">
          <Server className="mx-auto h-8 w-8 text-accent" aria-hidden="true" />
          <h2 className="mt-3 text-lg font-semibold">No server is connected yet</h2>
          <p className="mx-auto mt-1 max-w-md text-sm text-ink-secondary">One command installs the agent on a Linux VPS. After that its load, containers and security show up here.</p>
          <button onClick={onOpenConnectVPS} className={`${btnPrimary} mt-4`}>
            Create the install command
          </button>
        </div>
      )}

      <ul className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {nodes.map((n) => {
          const m = n.latest_metrics
          const active = selectedId === n.id
          const h = security?.hosts.find((x) => x.node_id === n.id)
          const crit = (h?.findings || []).filter((f) => !f.accepted && f.severity === 'critical').length
          return (
            <li key={n.id}>
              <button
                type="button"
                aria-pressed={active}
                onClick={() => navigate('vps', n.id, tab === 'metrics' ? '' : tab)}
                className={`flex h-full w-full flex-col gap-3 rounded-[24px] border bg-canvas p-4 text-left transition sm:p-5 ${active ? 'border-ink-primary shadow-card-float' : 'border-hairline hover:border-ink-micro'}`}
              >
                <span className="flex items-start justify-between gap-2">
                  <span className="min-w-0">
                    <span className="block truncate text-base font-semibold">{n.name}</span>
                    <span className="block truncate font-mono text-xs text-ink-secondary">{n.spec?.public_ip || n.spec?.private_ip || n.hostname}</span>
                  </span>
                  <StatusBadge status={n.status} />
                </span>
                <Meter label="CPU" detail={n.spec?.cpu_cores ? `${n.spec.cpu_cores} cores` : ''} pct={m?.cpu_pct || 0} />
                <Meter label="Memory" detail={n.spec?.total_mem_bytes ? `of ${formatBytes(n.spec.total_mem_bytes)}` : ''} pct={memPct(n)} />
                <Meter label="Disk" detail={m?.disk_total_bytes ? `of ${formatBytes(m.disk_total_bytes)}` : ''} pct={m?.disk_used_pct || 0} />
                <span className="flex flex-wrap justify-between gap-x-3 border-t border-hairline pt-2 text-xs text-ink-secondary">
                  <span>{n.containers_count === 1 ? '1 container' : `${n.containers_count} containers`}</span>
                  {crit > 0 && <span className="font-semibold text-danger">{crit} critical security {crit === 1 ? 'finding' : 'findings'}</span>}
                  <span>seen {timeAgo(n.last_seen_at)}</span>
                </span>
              </button>
            </li>
          )
        })}
      </ul>

      {node && (
        <section aria-label={node.name} className="min-w-0 rounded-[24px] border border-hairline bg-surface-outer p-3 sm:p-6">
          <div className="flex flex-wrap items-start justify-between gap-3 px-1">
            <div className="min-w-0">
              <h2 className="flex flex-wrap items-center gap-2.5 text-xl font-semibold sm:text-2xl">
                {node.name} <StatusBadge status={node.status} />
              </h2>
              <p className="mt-1 break-words text-xs text-ink-secondary">
                {[node.spec?.os, node.spec?.kernel && `kernel ${node.spec.kernel}`, node.spec?.arch, `agent ${node.agent_version || 'unknown'}`, node.latest_metrics?.uptime_sec && `up ${formatDuration(node.latest_metrics.uptime_sec * 1000)}`]
                  .filter(Boolean)
                  .join(' · ')}
              </p>
            </div>
            {canManage && (
              <button onClick={() => setDeleteOpen(true)} className={btnDanger}>
                <Trash2 className="h-4 w-4" aria-hidden="true" /> Remove
              </button>
            )}
          </div>

          <div className="mt-4">
            <Segmented<Tab>
              label="Server details"
              value={tab}
              onChange={(t) => navigate('vps', selectedId, t)}
              options={TABS.map((t) => (t.value === 'security' && openFindings > 0 ? { value: t.value, label: `Security (${openFindings})` } : t))}
            />
          </div>

          <div className="mt-4 space-y-4">
            {loadErr && <Notice tone="warn">Live details stopped: {loadErr}.</Notice>}
            {msg && (
              <Notice tone={msg.tone} onClose={() => setMsg(null)}>
                {msg.text}
              </Notice>
            )}
            {tab === 'metrics' && <Metrics node={node} points={metrics} range={range} onRange={setRange} />}
            {tab === 'security' && (
              <div className={cardCls}>{host ? <HostSecurity host={host} canManage={canManage} onChanged={onRefresh} /> : <Notice tone="info">No security data yet.</Notice>}</div>
            )}
            {tab === 'processes' && <Processes items={node.processes || []} onStop={setStopTarget} />}
            {tab === 'services' && <Services node={node} onRun={runService} />}
            {tab === 'terminal' && (
              <div>
                <p className="mb-3 text-sm text-ink-secondary">Commands go through the agent's own connection to Nodos, and each one is written to the audit log.</p>
                <TerminalPanel
                  title={`Shell on ${node.name}`}
                  subtitle={node.hostname}
                  output={termOut}
                  interactive
                  loading={termBusy}
                  promptHost={node.name}
                  onRunCommand={runShell}
                  onClear={() => setTermOut('')}
                  onOpenNewPage={() => window.open(`${window.location.origin}/?terminal=${encodeURIComponent(node.id)}`, '_blank', 'noopener,noreferrer')}
                />
              </div>
            )}
          </div>
        </section>
      )}

      {stopTarget && (
        <StopProcess
          process={stopTarget}
          host={node?.name || ''}
          onClose={() => setStopTarget(null)}
          onStop={async (password) => {
            const res = await command({ action: 'process_stop_permanent', target: String(stopTarget.pid), args: { password } })
            if (!res.success) throw new Error(res.error || res.stdout || 'The process is still running')
            setMsg({ tone: 'ok', text: res.stdout || `Process ${stopTarget.pid} was stopped.` })
            setStopTarget(null)
            void onRefresh()
          }}
        />
      )}

      <ConfirmModal
        open={deleteOpen && !!node}
        title={`Remove ${node?.name}`}
        description="Nodos forgets this server, its metric history and its containers. The agent on the server keeps running until you uninstall it."
        confirmWord={node?.name}
        confirmLabel="Remove server"
        onCancel={() => setDeleteOpen(false)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/nodes/${selectedId}`, { method: 'DELETE' })
          setDeleteOpen(false)
          navigate('vps')
          await onRefresh()
        }}
      />
    </div>
  )
}

function Metrics({ node, points, range, onRange }: { node: VPSNode; points: NodeMetricPoint[]; range: Range; onRange: (r: Range) => void }) {
  const series = useMemo(() => {
    const pick = (fn: (p: NodeMetricPoint) => number, peak?: (p: NodeMetricPoint) => number) => points.map((p) => ({ t: new Date(p.time).getTime(), v: fn(p), peak: peak?.(p) }))
    return {
      cpu: pick((p) => p.cpu_pct, (p) => p.cpu_max_pct),
      mem: pick((p) => (p.mem_total_bytes > 0 ? (p.mem_used_bytes / p.mem_total_bytes) * 100 : 0)),
      disk: pick((p) => p.disk_used_pct),
      load: pick((p) => p.load_1m),
      rx: pick((p) => p.net_rx_bps),
      tx: pick((p) => p.net_tx_bps),
    }
  }, [points])
  const pct = (v: number) => `${v.toFixed(v < 10 ? 1 : 0)}%`
  const rate = (v: number) => `${formatBytes(v)}/s`
  const m = node.latest_metrics
  const empty = 'No samples in this period.'
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented label="Period" options={RANGES} value={range} onChange={onRange} />
        {m && (
          <p className="text-sm text-ink-secondary">
            Load {m.load_1m} / {m.load_5m} / {m.load_15m} on {node.spec?.cpu_cores || '?'} cores
            {m.swap_total_bytes > 0 && `, swap ${formatBytes(m.swap_used_bytes)} of ${formatBytes(m.swap_total_bytes)}`}
          </p>
        )}
      </div>
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div className={cardCls}>
          <TimeChart title="CPU" points={series.cpu} format={pct} max={100} emptyText={empty} />
        </div>
        <div className={cardCls}>
          <TimeChart title="Memory" points={series.mem} format={pct} max={100} emptyText={empty} />
        </div>
        <div className={cardCls}>
          <TimeChart title="Disk" points={series.disk} format={pct} max={100} emptyText={empty} />
        </div>
        <div className={cardCls}>
          <TimeChart title="Load, 1 minute" points={series.load} format={(v) => v.toFixed(2)} emptyText={empty} />
        </div>
        <div className={cardCls}>
          <TimeChart title="Network in" points={series.rx} format={rate} emptyText={empty} />
        </div>
        <div className={cardCls}>
          <TimeChart title="Network out" points={series.tx} format={rate} emptyText={empty} />
        </div>
      </div>
    </div>
  )
}

function Processes({ items, onStop }: { items: ProcessInfo[]; onStop: (p: ProcessInfo) => void }) {
  const [sort, setSort] = useState<'mem' | 'cpu'>('mem')
  const [query, setQuery] = useState('')
  const q = query.toLowerCase()
  const shown = items.filter((p) => !q || `${p.command} ${p.name} ${p.user} ${p.pid}`.toLowerCase().includes(q)).sort((a, b) => (sort === 'cpu' ? b.cpu_pct - a.cpu_pct : b.mem_mb - a.mem_mb))
  return (
    <div className={cardCls}>
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="min-w-0 flex-1 basis-52 sm:max-w-xs">
          <Field label="Find a process">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} className={inputCls} />}</Field>
        </div>
        <Segmented
          label="Sort by"
          value={sort}
          onChange={setSort}
          options={[
            { value: 'mem', label: 'By memory' },
            { value: 'cpu', label: 'By CPU' },
          ]}
        />
      </div>
      <ul className="mt-3 divide-y divide-hairline">
        {shown.length === 0 && <li className="py-3 text-sm text-ink-secondary">No process to show.</li>}
        {shown.map((p) => (
          <li key={p.pid} className="flex flex-wrap items-center gap-3 py-2">
            <div className="min-w-0 flex-1 basis-60">
              <p className="line-clamp-2 break-all font-mono text-xs" title={p.command}>
                {p.command || p.name}
              </p>
              <p className="text-xs text-ink-secondary">
                PID {p.pid}
                {p.user && `, ${p.user}`}
              </p>
            </div>
            <span className="font-mono text-sm">
              {p.mem_mb.toFixed(0)} MB, CPU {p.cpu_pct.toFixed(1)}%
            </span>
            <button onClick={() => onStop(p)} aria-label={`Stop process ${p.pid}, ${p.name}`} className={btnDanger}>
              <PowerOff className="h-4 w-4" aria-hidden="true" /> Stop
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function Services({ node, onRun }: { node: VPSNode; onRun: (unit: string, op: 'restart' | 'logs') => Promise<void> }) {
  const [query, setQuery] = useState('')
  const [busy, setBusy] = useState('')
  const [restart, setRestart] = useState('')
  const q = query.toLowerCase()
  const units = (node.systemd_units || [])
    .filter((u) => !q || `${u.name} ${u.description}`.toLowerCase().includes(q))
    .sort((a, b) => Number(b.active_state === 'failed') - Number(a.active_state === 'failed') || a.name.localeCompare(b.name))
  const run = async (unit: string, op: 'restart' | 'logs') => {
    setBusy(unit)
    await onRun(unit, op)
    setBusy('')
  }
  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <div className={cardCls}>
        <h3 className="text-sm font-semibold">Services</h3>
        <div className="mt-2">
          <Field label="Find a service">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} className={inputCls} />}</Field>
        </div>
        <ul className="mt-2 max-h-[480px] divide-y divide-hairline overflow-y-auto">
          {units.length === 0 && <li className="py-3 text-sm text-ink-secondary">No service to show.</li>}
          {units.map((u) => (
            <li key={u.name} className="flex flex-wrap items-center gap-2 py-2 pr-1">
              <div className="min-w-0 flex-1 basis-48">
                <p className="break-all font-mono text-xs font-semibold">{u.name}</p>
                <p className="break-words text-xs text-ink-secondary">{u.description}</p>
              </div>
              <StatusBadge status={u.active_state} />
              <button disabled={busy !== ''} onClick={() => void run(u.name, 'logs')} aria-label={`Log of ${u.name}`} className={btnSecondary}>
                {busy === u.name && <Spinner />} Log
              </button>
              <button disabled={busy !== ''} onClick={() => setRestart(u.name)} aria-label={`Restart ${u.name}`} className={btnSecondary}>
                Restart
              </button>
            </li>
          ))}
        </ul>
      </div>
      <div className={cardCls}>
        <h3 className="text-sm font-semibold">Cron jobs</h3>
        <ul className="mt-2 max-h-[540px] divide-y divide-hairline overflow-y-auto">
          {(node.cron_jobs || []).length === 0 && <li className="py-3 text-sm text-ink-secondary">No cron job was found.</li>}
          {(node.cron_jobs || []).map((c, i) => (
            <li key={i} className="py-2">
              <p className="font-mono text-xs font-semibold">{c.schedule}</p>
              <p className="mt-0.5 break-all font-mono text-xs">{c.command}</p>
              <p className="mt-0.5 break-all text-xs text-ink-secondary">
                {c.user && `as ${c.user}, `}
                {c.source}
              </p>
            </li>
          ))}
        </ul>
      </div>
      <ConfirmModal
        open={restart !== ''}
        title={`Restart ${restart}?`}
        description={`Whatever depends on it on ${node.name} is interrupted while it restarts.`}
        confirmLabel="Restart"
        onCancel={() => setRestart('')}
        onConfirm={async () => {
          const unit = restart
          setRestart('')
          await run(unit, 'restart')
        }}
      />
    </div>
  )
}

function StopProcess({ process: p, host, onClose, onStop }: { process: ProcessInfo; host: string; onClose: () => void; onStop: (password: string) => Promise<void> }) {
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  return (
    <Modal title="Stop this process for good" description={`PID ${p.pid} on ${host}, using ${p.mem_mb.toFixed(0)} MB`} onClose={() => !busy && onClose()}>
      <form
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          setError('')
          try {
            await onStop(password)
          } catch (err: any) {
            setPassword('')
            setError(err.message)
            setBusy(false)
          }
        }}
        className="space-y-4"
      >
        <p className="break-all rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs">{p.command}</p>
        <p className="text-sm text-ink-secondary">
          The process stops now. If a service started it, that service is also disabled so it does not come back after a reboot. Core processes such as sshd, dockerd and the agent itself are protected.
        </p>
        <Field label="Your Nodos password">
          {(id) => <input id={id} data-autofocus type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className={inputCls} />}
        </Field>
        {error && <Notice tone="error">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" onClick={onClose} disabled={busy} className={btnSecondary}>
            Cancel
          </button>
          <button type="submit" disabled={busy || !password} className={btnPrimary}>
            {busy ? <Spinner /> : <PowerOff className="h-4 w-4" aria-hidden="true" />} Stop process
          </button>
        </div>
      </form>
    </Modal>
  )
}
