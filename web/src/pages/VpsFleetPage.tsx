import { useEffect, useState } from 'react'
import { Server, Cpu, HardDrive, RefreshCw, Terminal, Trash2 } from 'lucide-react'
import { NodeMetricPoint, VPSNode } from '../types'
import { apiFetch, formatBytes, timeAgo } from '../lib/api'
import { LatencyLineChart, StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'
import { ConfirmModal } from '../components/ConfirmModal'

interface VpsFleetPageProps {
  nodes: VPSNode[]
  onRefresh: () => void
  onOpenConnectVPS: () => void
}

export function VpsFleetPage({ nodes, onRefresh, onOpenConnectVPS }: VpsFleetPageProps) {
  const [selectedId, setSelectedId] = useState<string>(nodes[0]?.id || '')
  const [detail, setDetail] = useState<VPSNode | null>(null)
  const [metrics, setMetrics] = useState<NodeMetricPoint[]>([])
  const [tab, setTab] = useState<'metrics' | 'systemd' | 'terminal'>('metrics')
  const [termOut, setTermOut] = useState('')
  const [termBusy, setTermBusy] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<VPSNode | null>(null)

  useEffect(() => {
    if (!selectedId && nodes.length > 0) {
      setSelectedId(nodes[0].id)
    }
  }, [nodes, selectedId])

  useEffect(() => {
    if (!selectedId) {
      setDetail(null)
      return
    }
    let active = true
    const load = async () => {
      try {
        const res = await apiFetch<{ node: VPSNode }>(`/api/v1/nodes/${selectedId}`)
        const mRes = await apiFetch<{ items: NodeMetricPoint[] }>(`/api/v1/nodes/${selectedId}/metrics?range=1h`)
        if (active) {
          setDetail(res.node)
          setMetrics(mRes.items || [])
        }
      } catch {
        // ignore transient error
      }
    }
    load()
    const timer = setInterval(load, 5000)
    return () => {
      active = false
      clearInterval(timer)
    }
  }, [selectedId])

  const runShell = async (cmd: string) => {
    if (!detail) return
    setTermBusy(true)
    try {
      const res = await apiFetch<{ stdout: string; stderr?: string; error?: string }>(
        `/api/v1/nodes/${detail.id}/command`,
        {
          method: 'POST',
          body: JSON.stringify({ action: 'shell_exec', target: cmd }),
        }
      )
      setTermOut((prev) => `${prev ? prev + '\n' : ''}$ ${cmd}\n${res.stdout || res.error || ''}`)
    } catch (err: any) {
      setTermOut((prev) => `${prev ? prev + '\n' : ''}$ ${cmd}\nError: ${err.message}`)
    } finally {
      setTermBusy(false)
    }
  }

  const runSystemdOp = async (unit: string, op: string) => {
    if (!detail) return
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(
        `/api/v1/nodes/${detail.id}/command`,
        {
          method: 'POST',
          body: JSON.stringify({
            action: op === 'logs' ? 'systemd_logs' : 'systemd_action',
            target: unit,
            args: { op, lines: '80' },
          }),
        }
      )
      setTermOut(`# systemctl ${op} ${unit}\n${res.stdout || res.error || 'Done'}`)
      setTab('terminal')
    } catch (err: any) {
      setTermOut(`Error: ${err.message}`)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    await apiFetch(`/api/v1/nodes/${deleteTarget.id}`, { method: 'DELETE' })
    setDeleteTarget(null)
    setSelectedId('')
    onRefresh()
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            VPS Fleet <span className="text-ink-display-muted">({nodes.length} nodes)</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Real-time hardware metrics, processes, systemd units, cron jobs, and remote shell.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <button
            onClick={onRefresh}
            className="inline-flex items-center gap-1.5 rounded-[14px] bg-surface-tile px-3.5 py-2 text-xs font-medium hover:bg-hairline"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            Refresh
          </button>
          <button
            onClick={onOpenConnectVPS}
            className="rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
          >
            + Connect New VPS
          </button>
        </div>
      </div>

      {/* VPS Card Grid */}
      <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
        {nodes.length === 0 ? (
          <div className="col-span-full rounded-[28px] border border-hairline bg-graph-paper p-10 text-center">
            <Server className="mx-auto h-9 w-9 text-vermilion" />
            <h3 className="mt-3 text-lg font-semibold">No VPS servers connected yet</h3>
            <p className="mt-1 text-sm text-ink-secondary">
              Install nodos-agent on any Linux VPS with one command to stream telemetry and manage containers.
            </p>
            <button
              onClick={onOpenConnectVPS}
              className="mt-4 rounded-[14px] bg-vermilion px-5 py-2.5 text-sm font-semibold text-white transition hover:brightness-110"
            >
              Generate Enrollment Command
            </button>
          </div>
        ) : (
          nodes.map((n) => {
            const hm = n.latest_metrics
            const memPct =
              hm && hm.mem_total_bytes > 0
                ? (hm.mem_used_bytes / hm.mem_total_bytes) * 100
                : 0
            const active = selectedId === n.id
            return (
              <div
                key={n.id}
                onClick={() => setSelectedId(n.id)}
                className={`cursor-pointer rounded-[24px] border p-5 transition ${
                  active
                    ? 'border-dark-base bg-canvas shadow-card-float'
                    : 'border-hairline bg-canvas hover:border-ink-micro'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="text-base font-semibold text-ink-primary">{n.name}</div>
                    <div className="font-mono text-xs text-ink-micro">
                      {n.hostname} · {n.spec?.private_ip || 'pending'}
                    </div>
                  </div>
                  <StatusBadge status={n.status} />
                </div>

                <div className="mt-4 space-y-2.5 text-xs">
                  <div>
                    <div className="flex justify-between text-ink-secondary">
                      <span className="inline-flex items-center gap-1">
                        <Cpu className="h-3 w-3" /> CPU ({n.spec?.cpu_cores || 0} cores)
                      </span>
                      <span className="font-mono font-semibold text-ink-primary">
                        {(hm?.cpu_pct ?? 0).toFixed(1)}%
                      </span>
                    </div>
                    <div className="mt-1 h-2 overflow-hidden rounded-full bg-surface-tile">
                      <div
                        className="h-full rounded-full bg-vermilion"
                        style={{ width: `${Math.min(100, hm?.cpu_pct ?? 0)}%` }}
                      />
                    </div>
                  </div>

                  <div>
                    <div className="flex justify-between text-ink-secondary">
                      <span>RAM ({formatBytes(n.spec?.total_mem_bytes || 0)})</span>
                      <span className="font-mono font-semibold text-ink-primary">
                        {memPct.toFixed(1)}%
                      </span>
                    </div>
                    <div className="mt-1 h-2 overflow-hidden rounded-full bg-surface-tile">
                      <div
                        className="h-full rounded-full bg-violet"
                        style={{ width: `${Math.min(100, memPct)}%` }}
                      />
                    </div>
                  </div>

                  <div>
                    <div className="flex justify-between text-ink-secondary">
                      <span className="inline-flex items-center gap-1">
                        <HardDrive className="h-3 w-3" /> Disk
                      </span>
                      <span className="font-mono font-semibold text-ink-primary">
                        {(hm?.disk_used_pct ?? 0).toFixed(1)}%
                      </span>
                    </div>
                    <div className="mt-1 h-2 overflow-hidden rounded-full bg-surface-tile">
                      <div
                        className="h-full rounded-full bg-amber"
                        style={{ width: `${Math.min(100, hm?.disk_used_pct ?? 0)}%` }}
                      />
                    </div>
                  </div>
                </div>

                <div className="mt-4 flex items-center justify-between border-t border-hairline pt-3 text-[11px] text-ink-micro">
                  <span>{n.containers_count} containers</span>
                  <span>Seen {timeAgo(n.last_seen_at)}</span>
                </div>
              </div>
            )
          })
        )}
      </div>

      {/* Selected Node Detail */}
      {detail && (
        <div className="rounded-[32px] border border-hairline bg-surface-outer p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div>
              <div className="flex items-center gap-2.5">
                <h2 className="text-2xl font-semibold text-ink-primary">{detail.name}</h2>
                <StatusBadge status={detail.status} />
              </div>
              <p className="mt-1 font-mono text-xs text-ink-secondary">
                {detail.spec?.os} · Kernel {detail.spec?.kernel} · {detail.spec?.arch} · Agent {detail.agent_version}
              </p>
            </div>

            <div className="flex items-center gap-2">
              <div className="flex rounded-full bg-surface-tile p-1 text-xs font-medium">
                {(['metrics', 'systemd', 'terminal'] as const).map((t) => (
                  <button
                    key={t}
                    onClick={() => setTab(t)}
                    className={`rounded-full px-3.5 py-1.5 capitalize transition ${
                      tab === t
                        ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                        : 'text-ink-secondary hover:text-ink-primary'
                    }`}
                  >
                    {t === 'terminal' ? 'Web Terminal' : t}
                  </button>
                ))}
              </div>
              <button
                onClick={() => setDeleteTarget(detail)}
                className="flex h-9 w-9 items-center justify-center rounded-[12px] bg-canvas text-ink-secondary hover:text-vermilion"
                title="Remove VPS node"
              >
                <Trash2 className="h-4 w-4" />
              </button>
            </div>
          </div>

          {tab === 'metrics' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <div className="rounded-[24px] bg-canvas p-5">
                <h3 className="text-sm font-semibold">CPU History (Last 1h)</h3>
                <p className="mb-3 text-xs text-ink-micro">
                  Load Average: {detail.latest_metrics?.load_1m ?? 0} / {detail.latest_metrics?.load_5m ?? 0} / {detail.latest_metrics?.load_15m ?? 0}
                </p>
                {(() => {
                  const rawCpu = metrics.map((m) => m.cpu_pct)
                  const cpuValues = rawCpu.length > 1 && rawCpu[0] === 0 ? rawCpu.slice(1) : rawCpu
                  const nowCpu = detail.latest_metrics?.cpu_pct ?? 0
                  return (
                    <LatencyLineChart
                      values={cpuValues}
                      unit="%"
                      maxScale={100}
                      emptyText="Waiting for CPU history samples..."
                      badgeText={`${nowCpu.toFixed(1)}% now`}
                      badgeTone={nowCpu >= 85 ? 'error' : 'ok'}
                    />
                  )
                })()}
                <div className="mt-4 grid grid-cols-2 gap-3 text-xs">
                  <div className="rounded-[14px] bg-surface-tile p-3">
                    <div className="text-ink-secondary">Network RX</div>
                    <div className="mt-1 font-mono text-sm font-semibold">
                      {formatBytes(detail.latest_metrics?.net_rx_bps || 0)}/s
                    </div>
                  </div>
                  <div className="rounded-[14px] bg-surface-tile p-3">
                    <div className="text-ink-secondary">Network TX</div>
                    <div className="mt-1 font-mono text-sm font-semibold">
                      {formatBytes(detail.latest_metrics?.net_tx_bps || 0)}/s
                    </div>
                  </div>
                </div>
              </div>

              <div className="rounded-[24px] bg-canvas p-5">
                <h3 className="text-sm font-semibold">Top Host Processes</h3>
                <div className="mt-3 max-h-[260px] overflow-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-hairline text-ink-micro">
                      <tr>
                        <th className="py-2">PID</th>
                        <th className="py-2">Command</th>
                        <th className="py-2 text-right">Mem</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-hairline">
                      {(detail.processes || []).map((p) => (
                        <tr key={p.pid}>
                          <td className="py-2 font-mono text-ink-secondary">{p.pid}</td>
                          <td className="max-w-[220px] truncate py-2 font-mono">{p.command}</td>
                          <td className="py-2 text-right font-mono font-medium">
                            {p.mem_mb.toFixed(1)} MB
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            </div>
          )}

          {tab === 'systemd' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <div className="rounded-[24px] bg-canvas p-5">
                <h3 className="text-sm font-semibold">Systemd Services</h3>
                <div className="mt-3 max-h-[320px] space-y-2 overflow-auto">
                  {(detail.systemd_units || []).map((u) => (
                    <div
                      key={u.name}
                      className="flex items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-3.5 py-2.5 text-xs"
                    >
                      <div className="min-w-0">
                        <div className="truncate font-mono font-semibold">{u.name}</div>
                        <div className="truncate text-ink-micro">{u.description}</div>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <StatusBadge status={u.active_state} />
                        <button
                          onClick={() => runSystemdOp(u.name, 'restart')}
                          className="rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 font-medium text-ink-primary hover:bg-surface-tile"
                        >
                          Restart
                        </button>
                        <button
                          onClick={() => runSystemdOp(u.name, 'logs')}
                          className="rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 font-medium text-ink-primary hover:bg-surface-tile"
                        >
                          Logs
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              <div className="rounded-[24px] bg-canvas p-5">
                <h3 className="text-sm font-semibold">Scheduled Cron Jobs</h3>
                <div className="mt-3 max-h-[320px] space-y-2 overflow-auto">
                  {(detail.cron_jobs || []).length === 0 ? (
                    <p className="text-xs text-ink-secondary">No cron entries discovered.</p>
                  ) : (
                    (detail.cron_jobs || []).map((c, idx) => (
                      <div key={idx} className="rounded-[14px] bg-surface-outer p-3 font-mono text-xs">
                        <div className="text-vermilion">{c.schedule}</div>
                        <div className="mt-1 truncate text-ink-primary">{c.command}</div>
                        <div className="mt-1 text-xs text-ink-micro">{c.source}</div>
                      </div>
                    ))
                  )}
                </div>
              </div>
            </div>
          )}

          {tab === 'terminal' && (
            <div className="mt-6">
              <div className="mb-3 flex items-center gap-2 text-xs text-ink-secondary">
                <Terminal className="h-4 w-4 text-vermilion" />
                <span>Commands run over the outbound mTLS/WSS agent channel and are logged to the audit trail.</span>
              </div>
              <TerminalPanel
                title={`ssh ${detail.name}`}
                subtitle={detail.hostname}
                output={termOut}
                interactive
                loading={termBusy}
                promptHost={detail.name}
                onRunCommand={runShell}
                onClear={() => setTermOut('')}
                onOpenNewPage={() =>
                  window.open(
                    `${window.location.origin}/?terminal=${encodeURIComponent(detail.id)}`,
                    '_blank',
                    'noopener,noreferrer'
                  )
                }
              />
            </div>
          )}
        </div>
      )}

      <ConfirmModal
        open={!!deleteTarget}
        title="Remove VPS Node"
        description={`Removing "${deleteTarget?.name}" deletes its metric history and container snapshots from Nodos.`}
        confirmWord={deleteTarget?.name}
        confirmLabel="Remove VPS"
        onCancel={() => setDeleteTarget(null)}
        onConfirm={confirmDelete}
      />
    </div>
  )
}
