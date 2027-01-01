import { useCallback, useEffect, useState } from 'react'
import { BellOff, Download, Plus, Trash2 } from 'lucide-react'
import { AlertRule, AuditLog, Incident, IncidentTrend, MaintenanceWindow, VPSNode } from '../types'
import { apiFetch, formatDuration, timeAgo } from '../lib/api'
import { navigate } from '../lib/route'
import { IncidentBars, StatusBadge } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'
import { btnDanger, btnPrimary, btnSecondary, cardCls, Field, inputCls, Modal, Notice, PageHeader, Segmented, SeverityPill, Spinner, Steps } from '../components/ui'

interface AlertsAuditPageProps {
  tab: string
  nodes: VPSNode[]
  canManage: boolean
}

const TABS = [
  { value: 'rules', label: 'Incidents and rules' },
  { value: 'trends', label: 'Trends' },
  { value: 'maintenance', label: 'Mute alerts' },
  { value: 'audit', label: 'Audit log' },
] as const
type Tab = (typeof TABS)[number]['value']

/** Name, unit and a sensible start value per metric. A unit of null means the rule has no threshold. */
const METRICS: Record<string, { label: string; unit: string | null; start?: number; below?: boolean }> = {
  node_offline: { label: 'Server stopped reporting', unit: null },
  cpu_pct: { label: 'CPU', unit: '%', start: 90 },
  mem_pct: { label: 'Memory', unit: '%', start: 90 },
  disk_pct: { label: 'Disk', unit: '%', start: 85 },
  disk_forecast_days: { label: 'Days until the disk is full', unit: 'days', start: 7, below: true },
  endpoint_down: { label: 'Address is down', unit: null },
  endpoint_latency_ms: { label: 'Response time of an address', unit: 'ms', start: 2000 },
  ssl_expiry_days: { label: 'Days until a certificate ends', unit: 'days', start: 14, below: true },
  container_unhealthy: { label: 'Project container stopped or unhealthy', unit: null },
  systemd_failed: { label: 'Service failed', unit: null },
  backup_stale: { label: 'Hours since the last backup', unit: 'hours', start: 36 },
  backup_failed: { label: 'Backup failed', unit: null },
  os_updates: { label: 'Pending security updates', unit: 'updates', start: 1 },
  host_security: { label: 'Critical security findings on a server', unit: 'findings', start: 1 },
  ssh_failed_logins: { label: 'Failed SSH logins in 24 hours', unit: 'logins', start: 500 },
}
/** Metrics measured on a server, which can be limited to one. */
const PER_SERVER = new Set(['node_offline', 'cpu_pct', 'mem_pct', 'disk_pct', 'disk_forecast_days', 'os_updates', 'host_security', 'ssh_failed_logins'])

function describe(r: AlertRule): string {
  const m = METRICS[r.metric_type]
  if (!m) return `${r.metric_type} at ${r.threshold}`
  return m.unit === null ? m.label : `${m.label}: ${r.threshold} ${m.unit} or ${m.below ? 'less' : 'more'}`
}

export function AlertsAuditPage({ tab: rawTab, nodes, canManage }: AlertsAuditPageProps) {
  const tab: Tab = TABS.find((t) => t.value === rawTab)?.value || 'rules'
  return (
    <div className="space-y-6">
      <PageHeader title="Alerts">What went wrong, what Nodos warns about, and who did what.</PageHeader>
      <Segmented<Tab> label="Alerts view" options={TABS} value={tab} onChange={(t) => navigate('alerts', '', t)} />
      {tab === 'rules' && <Rules nodes={nodes} canManage={canManage} />}
      {tab === 'trends' && <Trends />}
      {tab === 'maintenance' && <Mute nodes={nodes} canManage={canManage} />}
      {tab === 'audit' && <Audit />}
    </div>
  )
}

function Rules({ nodes, canManage }: { nodes: VPSNode[]; canManage: boolean }) {
  const [rules, setRules] = useState<AlertRule[] | null>(null)
  const [metrics, setMetrics] = useState<string[]>([])
  const [incidents, setIncidents] = useState<Incident[]>([])
  const [show, setShow] = useState<'active' | 'all'>('active')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<AlertRule | null>(null)

  const load = useCallback(async () => {
    const [r, i] = await Promise.all([
      apiFetch<{ items: AlertRule[] | null; metric_types?: Record<string, string> }>('/api/v1/alerts/rules'),
      apiFetch<{ items: Incident[] | null }>('/api/v1/incidents?status=all'),
    ])
    setRules(r.items || [])
    setMetrics(Object.keys(r.metric_types || {}))
    setIncidents(i.items || [])
  }, [])

  useEffect(() => {
    const tick = () => {
      if (!document.hidden) load().catch((err) => setError(err.message))
    }
    tick()
    const timer = setInterval(tick, 20000)
    return () => clearInterval(timer)
  }, [load])

  const run = async (id: string, path: string, init: RequestInit) => {
    setBusy(id)
    setError('')
    try {
      await apiFetch(path, init)
      await load()
    } catch (err: any) {
      setError(err.message)
    } finally {
      setBusy('')
    }
  }

  const active = incidents.filter((i) => i.status !== 'resolved')
  const list = show === 'active' ? active : incidents
  const nodeName = (id: string) => nodes.find((n) => n.id === id)?.name || id

  return (
    <div className="space-y-4">
      {error && (
        <Notice tone="error" onClose={() => setError('')}>
          {error}
        </Notice>
      )}
      <section className={cardCls} aria-labelledby="incidents-h">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="incidents-h" className="text-lg font-medium">
            Incidents
          </h2>
          <Segmented
            label="Which incidents"
            value={show}
            onChange={setShow}
            options={[
              { value: 'active', label: `Active (${active.length})` },
              { value: 'all', label: 'Last 100' },
            ]}
          />
        </div>
        {rules !== null && list.length === 0 && <p className="mt-2 text-sm text-ink-secondary">{show === 'active' ? 'Nothing is wrong right now.' : 'No incident was recorded.'}</p>}
        <ul className="mt-1 divide-y divide-hairline">
          {list.map((i) => (
            <li key={i.id} className="flex flex-wrap items-center gap-3 py-3">
              <div className="min-w-0 flex-1 basis-64">
                <p className="flex flex-wrap items-center gap-2">
                  <SeverityPill severity={i.severity} />
                  <span className="min-w-0 break-words text-sm font-semibold">{i.title}</span>
                </p>
                <p className="mt-0.5 break-words text-sm text-ink-secondary"><Steps text={i.details} /></p>
                <p className="text-xs text-ink-secondary">
                  {i.target_name}, started {timeAgo(i.created_at)}
                  {i.resolved_at && `, ended ${timeAgo(i.resolved_at)}`}
                  {i.ack_by && `, seen by ${i.ack_by}`}
                </p>
              </div>
              <StatusBadge status={i.status} />
              {i.status === 'open' && (
                <button disabled={busy !== ''} onClick={() => void run(i.id, `/api/v1/incidents/${i.id}/ack`, { method: 'POST' })} className={btnSecondary}>
                  I am on it
                </button>
              )}
              {i.status !== 'resolved' && (
                <button disabled={busy !== ''} onClick={() => void run(i.id, `/api/v1/incidents/${i.id}/resolve`, { method: 'POST' })} className={btnSecondary}>
                  {busy === i.id && <Spinner />} Resolve
                </button>
              )}
            </li>
          ))}
        </ul>
      </section>

      <section className={cardCls} aria-labelledby="rules-h">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="rules-h" className="text-lg font-medium">
            Rules ({rules?.length ?? 0})
          </h2>
          <button onClick={() => setAdding(true)} className={btnPrimary}>
            <Plus className="h-4 w-4" aria-hidden="true" /> Add rule
          </button>
        </div>
        {rules?.length === 0 && <p className="mt-2 text-sm text-ink-secondary">No rule, so nothing raises an alert.</p>}
        <ul className="mt-1 divide-y divide-hairline">
          {(rules || []).map((r) => (
            <li key={r.id} className="flex flex-wrap items-center gap-3 py-2.5">
              <div className="min-w-0 flex-1 basis-60">
                <p className="break-words text-sm font-semibold">{r.name}</p>
                <p className="break-words text-xs text-ink-secondary">
                  {describe(r)}
                  {r.target_id && r.target_id !== '*' && `, on ${nodeName(r.target_id)}`}, to {r.uses_default_channel ? 'the default channel' : `${r.channel_type} ${r.channel_target_hint || ''}`}
                </p>
              </div>
              <label className="flex min-h-11 cursor-pointer items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  role="switch"
                  checked={r.enabled}
                  disabled={busy !== ''}
                  aria-label={`${r.name} is on`}
                  onChange={() => void run(r.id, `/api/v1/alerts/rules/${r.id}`, { method: 'PATCH', body: JSON.stringify({ enabled: !r.enabled }) })}
                  className="switch"
                />
                {r.enabled ? 'On' : 'Off'}
              </label>
              {canManage && (
                <button onClick={() => setRemoving(r)} aria-label={`Delete rule ${r.name}`} className={btnDanger}>
                  <Trash2 className="h-4 w-4" aria-hidden="true" /> Delete
                </button>
              )}
            </li>
          ))}
        </ul>
      </section>

      {adding && (
        <AddRule
          metrics={metrics}
          nodes={nodes}
          onClose={() => setAdding(false)}
          onAdded={async () => {
            setAdding(false)
            await load().catch((err) => setError(err.message))
          }}
        />
      )}
      <ConfirmModal
        open={!!removing}
        title={`Delete ${removing?.name}?`}
        description="Nodos stops warning about this. To pause it instead, switch it off."
        confirmLabel="Delete rule"
        onCancel={() => setRemoving(null)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/alerts/rules/${removing!.id}`, { method: 'DELETE' })
          setRemoving(null)
          await load()
        }}
      />
    </div>
  )
}

function AddRule({ metrics, nodes, onClose, onAdded }: { metrics: string[]; nodes: VPSNode[]; onClose: () => void; onAdded: () => Promise<void> }) {
  const [metric, setMetric] = useState('cpu_pct')
  const [name, setName] = useState('')
  const [threshold, setThreshold] = useState('90')
  const [target, setTarget] = useState('')
  const [minutes, setMinutes] = useState('0')
  const [channel, setChannel] = useState('default')
  const [channelTarget, setChannelTarget] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const m = METRICS[metric]

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await apiFetch('/api/v1/alerts/rules', {
        method: 'POST',
        body: JSON.stringify({
          name: name.trim() || m?.label || metric,
          metric_type: metric,
          threshold: m?.unit === null ? 0 : Number(threshold),
          target_id: PER_SERVER.has(metric) ? target : '',
          duration_sec: Number(minutes) * 60,
          channel_type: channel === 'default' ? '' : channel,
          channel_target: channel === 'default' ? '' : channelTarget,
        }),
      })
      await onAdded()
    } catch (err: any) {
      setError(err.message)
      setBusy(false)
    }
  }

  return (
    <Modal title="Add an alert rule" onClose={onClose}>
      <form onSubmit={submit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div className="sm:col-span-2">
          <Field label="Warn me about">
            {(id) => (
              <select
                id={id}
                data-autofocus
                value={metric}
                onChange={(e) => {
                  setMetric(e.target.value)
                  setThreshold(String(METRICS[e.target.value]?.start ?? 1))
                }}
                className={inputCls}
              >
                {(metrics.length ? metrics : Object.keys(METRICS))
                  .map((k) => ({ k, label: METRICS[k]?.label || k }))
                  .sort((a, b) => a.label.localeCompare(b.label))
                  .map(({ k, label }) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
              </select>
            )}
          </Field>
        </div>
        {m?.unit !== null && (
          <Field label={`At this many ${m?.unit || ''} or ${m?.below ? 'less' : 'more'}`}>
            {(id) => <input id={id} type="number" min={0} step="any" required value={threshold} onChange={(e) => setThreshold(e.target.value)} className={inputCls} />}
          </Field>
        )}
        <Field label="After it lasts">
          {(id) => (
            <select id={id} value={minutes} onChange={(e) => setMinutes(e.target.value)} className={inputCls}>
              <option value="0">Right away</option>
              <option value="2">2 minutes</option>
              <option value="5">5 minutes</option>
              <option value="15">15 minutes</option>
            </select>
          )}
        </Field>
        {PER_SERVER.has(metric) && (
          <Field label="Server">
            {(id) => (
              <select id={id} value={target} onChange={(e) => setTarget(e.target.value)} className={inputCls}>
                <option value="">All servers</option>
                {nodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
        )}
        <Field label="Send to">
          {(id) => (
            <select id={id} value={channel} onChange={(e) => setChannel(e.target.value)} className={inputCls}>
              <option value="default">Default channel from Settings</option>
              <option value="telegram">Telegram</option>
              <option value="discord">Discord</option>
              <option value="slack">Slack</option>
              <option value="webhook">Webhook</option>
            </select>
          )}
        </Field>
        {channel !== 'default' && (
          <div className="sm:col-span-2">
            <Field label={channel === 'telegram' ? 'Bot token, a | sign, then the chat id' : 'Webhook address'} hint="Stored encrypted.">
              {(id) => <input id={id} required autoComplete="off" spellCheck={false} value={channelTarget} onChange={(e) => setChannelTarget(e.target.value)} className={`${inputCls} font-mono`} />}
            </Field>
          </div>
        )}
        <div className="sm:col-span-2">
          <Field label="Name (optional)">{(id) => <input id={id} maxLength={120} value={name} onChange={(e) => setName(e.target.value)} placeholder={m?.label} className={inputCls} />}</Field>
        </div>
        {error && (
          <div className="sm:col-span-2">
            <Notice tone="error">{error}</Notice>
          </div>
        )}
        <div className="flex flex-wrap justify-end gap-2 sm:col-span-2">
          <button type="button" onClick={onClose} className={btnSecondary}>
            Cancel
          </button>
          <button type="submit" disabled={busy} className={btnPrimary}>
            {busy && <Spinner />} Add rule
          </button>
        </div>
      </form>
    </Modal>
  )
}

const PERIODS = [
  { value: '7', label: '7 days' },
  { value: '30', label: '30 days' },
] as const

function minutesText(m: number): string {
  if (m < 1) return 'less than a minute'
  return m < 60 ? `${m}m` : formatDuration(m * 60000)
}

/** How often things went wrong, and which problems keep coming back. */
function Trends() {
  const [days, setDays] = useState<'7' | '30'>('7')
  const [data, setData] = useState<IncidentTrend | null>(null)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)

  useEffect(() => {
    let active = true
    setError('')
    apiFetch<IncidentTrend>(`/api/v1/incidents/trend?days=${days}`)
      .then((d) => active && setData(d))
      .catch((err) => active && setError(err.message))
    return () => {
      active = false
    }
  }, [days, retry])

  const period = data && data.days.length === 7 ? '7 days' : '30 days'
  const diff = data ? data.total - data.previous : 0
  const change = diff === 0 ? 'the same as' : `${Math.abs(diff)} ${diff > 0 ? 'more' : 'fewer'} than`
  return (
    <div className="space-y-4">
      <Segmented label="Period" options={PERIODS} value={days} onChange={setDays} />
      {error && (
        <Notice
          tone="error"
          action={
            <button onClick={() => setRetry((n) => n + 1)} className={btnSecondary}>
              Try again
            </button>
          }
        >
          {error}
        </Notice>
      )}
      {!data && !error && (
        <p role="status" className="flex items-center gap-2 text-sm text-ink-secondary">
          <Spinner /> Loading
        </p>
      )}
      {data && (
        <>
          <section className={cardCls} aria-labelledby="trend-h">
            <h2 id="trend-h" className="text-lg font-medium">
              {data.total} {data.total === 1 ? 'incident' : 'incidents'} in {period}
            </h2>
            <p className="mb-4 text-sm text-ink-secondary">
              That is {change} the {period} before ({data.previous}).
            </p>
            <IncidentBars days={data.days} />
          </section>
          <section className={cardCls} aria-labelledby="repeat-h">
            <h2 id="repeat-h" className="text-lg font-medium">
              What comes back most
            </h2>
            <p className="text-sm text-ink-secondary">
              {data.top.length === 0 ? 'Nothing went wrong in this period.' : 'For a problem that keeps coming back, fix the cause or give its rule a limit that fits the server.'}
            </p>
            <ul className="mt-1 divide-y divide-hairline">
              {data.top.map((t) => (
                <li key={`${t.rule_id} ${t.target_name}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-3">
                  <div className="min-w-0 flex-1 basis-60">
                    <p className="flex flex-wrap items-center gap-2">
                      <SeverityPill severity={t.severity} />
                      <span className="min-w-0 break-words text-sm font-semibold">{t.rule_name}</span>
                    </p>
                    <p className="mt-0.5 break-words text-sm text-ink-secondary">
                      {t.target_name}, {t.open ? 'still open' : `last ${timeAgo(t.last_at)}`}
                    </p>
                  </div>
                  <p className="text-sm">
                    <span className="font-semibold tabular-nums">{t.count}x</span>
                    <span className="text-ink-secondary">, {minutesText(t.minutes)} in total</span>
                  </p>
                </li>
              ))}
            </ul>
          </section>
        </>
      )}
    </div>
  )
}

function Mute({ nodes, canManage }: { nodes: VPSNode[]; canManage: boolean }) {
  const [windows, setWindows] = useState<MaintenanceWindow[] | null>(null)
  const [reason, setReason] = useState('')
  const [minutes, setMinutes] = useState('60')
  const [target, setTarget] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')

  const load = useCallback(async () => setWindows((await apiFetch<{ items: MaintenanceWindow[] | null }>('/api/v1/maintenance')).items || []), [])
  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [load])

  const run = async (id: string, path: string, init: RequestInit) => {
    setBusy(id)
    setError('')
    try {
      await apiFetch(path, init)
      await load()
      return true
    } catch (err: any) {
      setError(err.message)
      return false
    } finally {
      setBusy('')
    }
  }

  const now = Date.now()
  return (
    <div className="space-y-4">
      <form
        onSubmit={async (e) => {
          e.preventDefault()
          if (await run('new', '/api/v1/maintenance', { method: 'POST', body: JSON.stringify({ name: reason, minutes: Number(minutes), target_type: target ? 'vps_node' : '', target_id: target }) })) setReason('')
        }}
        className={`${cardCls} grid grid-cols-1 items-end gap-4 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_auto]`}
      >
        <Field label="Reason">{(id) => <input id={id} required maxLength={200} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Database upgrade" className={inputCls} />}</Field>
        <Field label="Which alerts">
          {(id) => (
            <select id={id} value={target} onChange={(e) => setTarget(e.target.value)} className={inputCls}>
              <option value="">All alerts</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  About {n.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="For how long">
          {(id) => (
            <select id={id} value={minutes} onChange={(e) => setMinutes(e.target.value)} className={inputCls}>
              <option value="30">30 minutes</option>
              <option value="60">1 hour</option>
              <option value="120">2 hours</option>
              <option value="480">8 hours</option>
              <option value="1440">1 day</option>
              <option value="10080">7 days</option>
            </select>
          )}
        </Field>
        <button type="submit" disabled={busy !== ''} className={btnPrimary}>
          {busy === 'new' ? <Spinner /> : <BellOff className="h-4 w-4" aria-hidden="true" />} Mute now
        </button>
      </form>
      {error && <Notice tone="error">{error}</Notice>}
      <section className={cardCls} aria-label="Mute periods">
        {windows?.length === 0 && <p className="text-sm text-ink-secondary">Alerts have never been muted.</p>}
        <ul className="divide-y divide-hairline">
          {(windows || []).map((w) => {
            const live = new Date(w.starts_at).getTime() <= now && new Date(w.ends_at).getTime() >= now
            return (
              <li key={w.id} className="flex flex-wrap items-center gap-3 py-2.5">
                <div className="min-w-0 flex-1 basis-60">
                  <p className="break-words text-sm font-semibold">{w.name}</p>
                  <p className="text-xs text-ink-secondary">
                    {w.target_id === '*' ? 'All alerts' : nodes.find((n) => n.id === w.target_id)?.name || w.target_id}, {new Date(w.starts_at).toLocaleString()} to {new Date(w.ends_at).toLocaleString()}, by {w.created_by}
                  </p>
                </div>
                {live && <span className="rounded-full bg-warn-soft px-2.5 py-1 text-xs font-semibold text-warn-ink">Muted now</span>}
                {canManage && (
                  <button disabled={busy !== ''} onClick={() => void run(w.id, `/api/v1/maintenance/${w.id}`, { method: 'DELETE' })} aria-label={`${live ? 'End' : 'Delete'} ${w.name}`} className={btnSecondary}>
                    {live ? 'End now' : 'Delete'}
                  </button>
                )}
              </li>
            )
          })}
        </ul>
      </section>
    </div>
  )
}

function csvCell(v: string): string {
  // A leading = + - or @ would run as a formula in a spreadsheet.
  const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v
  return `"${safe.replace(/"/g, '""')}"`
}

function Audit() {
  const [items, setItems] = useState<AuditLog[] | null>(null)
  const [query, setQuery] = useState('')
  const [limit, setLimit] = useState(100)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    apiFetch<{ items: AuditLog[] | null }>(`/api/v1/audit-logs?limit=${limit}`)
      .then((r) => active && setItems(r.items || []))
      .catch((err) => active && setError(err.message))
    return () => {
      active = false
    }
  }, [limit])

  const q = query.toLowerCase()
  const shown = (items || []).filter((a) => !q || `${a.user_email} ${a.action} ${a.resource_type} ${a.resource_id} ${a.details} ${a.ip_addr}`.toLowerCase().includes(q))

  const download = () => {
    const rows = [['time', 'who', 'address', 'action', 'resource', 'details'], ...shown.map((a) => [a.created_at, a.user_email, a.ip_addr, a.action, `${a.resource_type}:${a.resource_id}`, a.details])]
    const url = URL.createObjectURL(new Blob([rows.map((r) => r.map(csvCell).join(',')).join('\r\n')], { type: 'text/csv' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `nodos-audit-${new Date().toISOString().slice(0, 10)}.csv`
    a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <section className={`${cardCls} space-y-3`} aria-label="Audit log">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1 basis-60 sm:max-w-sm">
          <Field label="Find">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Person, action, address" className={inputCls} />}</Field>
        </div>
        <button onClick={download} disabled={shown.length === 0} className={btnSecondary}>
          <Download className="h-4 w-4" aria-hidden="true" /> Download CSV
        </button>
      </div>
      {error && <Notice tone="error">{error}</Notice>}
      {items && shown.length === 0 && <p className="text-sm text-ink-secondary">Nothing matches.</p>}
      <ul className="divide-y divide-hairline">
        {shown.map((a) => (
          <li key={a.id} className="grid grid-cols-1 gap-x-4 gap-y-0.5 py-2.5 text-sm md:grid-cols-[minmax(0,1.1fr)_minmax(0,1.2fr)_minmax(0,2.4fr)]">
            <span className="text-xs text-ink-secondary">
              <time dateTime={a.created_at}>{new Date(a.created_at).toLocaleString()}</time>
              {a.ip_addr && <span className="block font-mono">{a.ip_addr}</span>}
            </span>
            <span className="min-w-0">
              <span className="block break-all font-mono text-xs font-semibold">{a.action}</span>
              <span className="block break-all text-xs text-ink-secondary">{a.user_email}</span>
            </span>
            <span className="min-w-0 break-words">{a.details}</span>
          </li>
        ))}
      </ul>
      {items && items.length >= limit && limit < 500 && (
        <button onClick={() => setLimit(500)} className={btnSecondary}>
          Load the last 500
        </button>
      )}
    </section>
  )
}
