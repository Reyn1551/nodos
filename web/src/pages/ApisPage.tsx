import { useCallback, useEffect, useMemo, useState } from 'react'
import { Check, ChevronDown, Pause, Pencil, Play, Plus, Radar, RefreshCw, Trash2 } from 'lucide-react'
import { APIEndpoint, APIMetricAggregate, ErrorGroup, Outage, Project, UptimeBucket } from '../types'
import { apiFetch, formatDuration, timeAgo } from '../lib/api'
import { hrefFor } from '../lib/route'
import { formatPct, StatusBadge, TimeChart, UptimeBars } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'
import { btnDanger, btnPrimary, btnSecondary, cardCls, Field, inputCls, Modal, Notice, PageHeader, Segmented, Spinner, Tone } from '../components/ui'

interface ApisPageProps {
  projects: Project[]
  /** An endpoint to open first. */
  selected: string
}

const POLL_MS = 15000

export function ApisPage({ projects, selected }: ApisPageProps) {
  const [endpoints, setEndpoints] = useState<APIEndpoint[] | null>(null)
  const [metrics, setMetrics] = useState<APIMetricAggregate[]>([])
  const [errors, setErrors] = useState<ErrorGroup[]>([])
  const [show, setShow] = useState<'all' | 'problems' | 'paused'>('all')
  const [project, setProject] = useState('')
  const [query, setQuery] = useState('')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [busy, setBusy] = useState('')
  const [open, setOpen] = useState(selected)
  const [editing, setEditing] = useState<APIEndpoint | 'new' | null>(null)
  const [removing, setRemoving] = useState<APIEndpoint | null>(null)

  const load = useCallback(async () => {
    const [e, m, err] = await Promise.all([
      apiFetch<{ items: APIEndpoint[] }>('/api/v1/apis'),
      apiFetch<{ items: APIMetricAggregate[] }>('/api/v1/apis/metrics'),
      apiFetch<{ items: ErrorGroup[] }>('/api/v1/errors'),
    ])
    setEndpoints(e.items || [])
    setMetrics(m.items || [])
    setErrors(err.items || [])
  }, [])

  useEffect(() => {
    const tick = () => {
      if (!document.hidden) load().catch((err) => setMsg({ tone: 'error', text: err.message }))
    }
    tick()
    const timer = setInterval(tick, POLL_MS)
    return () => clearInterval(timer)
  }, [load])

  useEffect(() => {
    if (selected) setOpen(selected)
  }, [selected])

  const run = async (id: string, fn: () => Promise<string | void>) => {
    setBusy(id)
    setMsg(null)
    try {
      const text = await fn()
      await load()
      if (text) setMsg({ tone: 'ok', text })
    } catch (err: any) {
      setMsg({ tone: 'error', text: err?.message || 'That did not work' })
    } finally {
      setBusy('')
    }
  }

  const discover = (list: Project[]) =>
    run('discover', async () => {
      if (list.length === 0) throw new Error('No project has a live app URL yet. Set one in the project settings first.')
      let added = 0
      const failed: string[] = []
      for (const p of list) {
        try {
          added += (await apiFetch<{ added_count: number }>(`/api/v1/projects/${p.id}/discover-apis`, { method: 'POST' })).added_count || 0
        } catch {
          failed.push(p.name)
        }
      }
      return `Looked at ${list.length} ${list.length === 1 ? 'project' : 'projects'}, added ${added} ${added === 1 ? 'check' : 'checks'}.${failed.length ? ` Could not scan ${failed.join(', ')}.` : ''}`
    })

  const names = useMemo(() => new Map(projects.map((p) => [p.id, p.name])), [projects])
  if (!endpoints) return msg ? <Notice tone={msg.tone}>{msg.text}</Notice> : <p className="flex items-center gap-2 p-6 text-sm text-ink-secondary"><Spinner /> Loading</p>

  const isProblem = (e: APIEndpoint) => !e.paused && (e.status === 'down' || e.status === 'degraded')
  const q = query.toLowerCase()
  const visible = endpoints.filter(
    (e) =>
      (show === 'all' || (show === 'paused' ? e.paused : isProblem(e))) &&
      (!project || (project === 'none' ? !names.has(e.project_id) : e.project_id === project)) &&
      (!q || `${e.name} ${e.url}`.toLowerCase().includes(q))
  )
  const groups = new Map<string, APIEndpoint[]>()
  for (const e of visible) {
    const key = names.has(e.project_id) ? e.project_id : ''
    groups.set(key, [...(groups.get(key) || []), e])
  }
  const sorted = [...groups].sort(([a], [b]) => (a === '' ? 1 : b === '' ? -1 : names.get(a)!.localeCompare(names.get(b)!)))

  return (
    <div className="space-y-6">
      <PageHeader
        title="APIs"
        count={endpoints.length}
        actions={
          <>
            <button onClick={() => void discover(projects.filter((p) => p.app_url))} disabled={busy !== ''} className={btnSecondary}>
              {busy === 'discover' ? <Spinner /> : <Radar className="h-4 w-4" aria-hidden="true" />} Find checks for me
            </button>
            <button onClick={() => setEditing('new')} className={btnPrimary}>
              <Plus className="h-4 w-4" aria-hidden="true" /> Add check
            </button>
          </>
        }
      >
        Nodos calls each address on a schedule and records when it was down, how fast it answered and when its certificate ends.
      </PageHeader>

      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          {msg.text}
        </Notice>
      )}

      <div className="flex flex-wrap items-end gap-3">
        <Segmented
          label="Show"
          value={show}
          onChange={setShow}
          options={[
            { value: 'all', label: `All (${endpoints.length})` },
            { value: 'problems', label: `Problems (${endpoints.filter(isProblem).length})` },
            { value: 'paused', label: `Paused (${endpoints.filter((e) => e.paused).length})` },
          ]}
        />
        <div className="min-w-0 flex-1 basis-40 sm:max-w-56">
          <Field label="Project">
            {(id) => (
              <select id={id} value={project} onChange={(e) => setProject(e.target.value)} className={inputCls}>
                <option value="">All projects</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
                <option value="none">No project</option>
              </select>
            )}
          </Field>
        </div>
        <div className="min-w-0 flex-1 basis-40 sm:max-w-64">
          <Field label="Find">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} className={inputCls} />}</Field>
        </div>
      </div>

      {visible.length === 0 && (
        <div className={`${cardCls} text-sm text-ink-secondary`}>
          {endpoints.length === 0 ? 'Nothing is checked yet. Add an address, or let Nodos find them from your projects.' : show === 'problems' ? 'No check has a problem.' : 'No check matches these filters.'}
        </div>
      )}

      {sorted.map(([pid, list]) => (
        <section key={pid} className={cardCls} aria-label={names.get(pid) || 'No project'}>
          <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
            {pid ? (
              <a href={hrefFor('projects', pid)} className="inline-flex min-h-11 items-center hover:underline">
                {names.get(pid)}
              </a>
            ) : (
              'No project'
            )}
            <span className="text-sm font-normal text-ink-secondary">
              {list.filter((e) => e.status === 'healthy' && !e.paused).length} of {list.length} healthy
            </span>
          </h2>
          <ul className="mt-1 divide-y divide-hairline">
            {list.map((ep) => (
              <li key={ep.id} className="py-3">
                <EndpointRow ep={ep} open={open === ep.id} onToggle={() => setOpen(open === ep.id ? '' : ep.id)} />
                {open === ep.id && (
                  <EndpointDetail
                    ep={ep}
                    busy={busy === ep.id}
                    onCheck={() => run(ep.id, async () => void (await apiFetch(`/api/v1/apis/${ep.id}/check`, { method: 'POST' })))}
                    onPause={() => run(ep.id, async () => void (await apiFetch(`/api/v1/apis/${ep.id}`, { method: 'PATCH', body: JSON.stringify({ paused: !ep.paused }) })))}
                    onEdit={() => setEditing(ep)}
                    onRemove={() => setRemoving(ep)}
                  />
                )}
              </li>
            ))}
          </ul>
        </section>
      ))}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Routes metrics={metrics} />
        <Errors errors={errors} names={names} busy={busy} onResolve={(e) => run(e.id, async () => { await apiFetch(`/api/v1/errors/${e.id}/resolve`, { method: 'POST' }); return 'Marked as fixed. It opens again by itself if it comes back.' })} />
      </div>

      {editing && (
        <EndpointForm
          endpoint={editing === 'new' ? null : editing}
          projects={projects}
          onClose={() => setEditing(null)}
          onSaved={async (text) => {
            setEditing(null)
            setMsg({ tone: 'ok', text })
            await load().catch(() => {})
          }}
        />
      )}
      <ConfirmModal
        open={!!removing}
        title={`Remove ${removing?.name}`}
        description="The check stops and its uptime history is deleted. To stop checking for a while, pause it instead."
        confirmLabel="Remove check"
        onCancel={() => setRemoving(null)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/apis/${removing!.id}`, { method: 'DELETE' })
          setRemoving(null)
          await load()
        }}
      />
    </div>
  )
}

function certDays(ep: APIEndpoint): number | null {
  return ep.ssl_expires_at ? Math.floor((new Date(ep.ssl_expires_at).getTime() - Date.now()) / 86400000) : null
}

function EndpointRow({ ep, open, onToggle }: { ep: APIEndpoint; open: boolean; onToggle: () => void }) {
  const days = certDays(ep)
  const failing = !ep.paused && ep.status === 'down'
  return (
    <div className="grid grid-cols-1 items-center gap-x-4 gap-y-2 md:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto]">
      <button type="button" onClick={onToggle} aria-expanded={open} className="flex min-w-0 items-center gap-2 rounded-[10px] text-left transition hover:bg-surface-tile">
        <ChevronDown className={`h-4 w-4 shrink-0 transition ${open ? '' : '-rotate-90'}`} aria-hidden="true" />
        <span className="min-w-0">
          <span className="block break-words text-sm font-semibold">{ep.name}</span>
          <span className="block truncate font-mono text-xs text-ink-secondary">{ep.url}</span>
        </span>
      </button>
      <div className="min-w-0">{ep.uptime ? <UptimeBars buckets={ep.uptime.bars} label={`${ep.name}, last 24 hours`} /> : <span className="text-xs text-ink-secondary">No history yet</span>}</div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm md:min-w-44 md:justify-end">
        <StatusBadge status={ep.paused ? 'paused' : ep.status} />
        <span className="font-mono text-xs">{ep.uptime ? formatPct(ep.uptime.pct_24h) : ''}</span>
        <span className="font-mono text-xs text-ink-secondary">{ep.last_latency_ms > 0 ? `${Math.round(ep.last_latency_ms)} ms` : ''}</span>
        {days !== null && days < 21 && <span className="text-xs font-semibold text-warn-ink">{days < 0 ? 'certificate expired' : `certificate ends in ${days}d`}</span>}
      </div>
      {failing && ep.last_error && <p className="break-words text-sm text-danger md:col-span-3">{ep.last_error}</p>}
    </div>
  )
}

type HistRange = '24h' | '7d' | '30d'

function EndpointDetail({ ep, busy, onCheck, onPause, onEdit, onRemove }: { ep: APIEndpoint; busy: boolean; onCheck: () => void; onPause: () => void; onEdit: () => void; onRemove: () => void }) {
  const [range, setRange] = useState<HistRange>('24h')
  const [data, setData] = useState<{ buckets: UptimeBucket[]; outages: Outage[] } | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    apiFetch<{ buckets: UptimeBucket[]; outages: Outage[] | null }>(`/api/v1/apis/${ep.id}/history?range=${range}`)
      .then((res) => {
        if (!active) return
        setData({ buckets: res.buckets || [], outages: res.outages || [] })
        setError('')
      })
      .catch((err) => active && setError(err.message))
    return () => {
      active = false
    }
  }, [ep.id, range, ep.last_checked_at])

  const latency = useMemo(() => (data?.buckets || []).filter((b) => b.ok > 0).map((b) => ({ t: new Date(b.start).getTime(), v: b.avg_ms, peak: b.max_ms })), [data])
  const days = certDays(ep)

  return (
    <div className="mt-3 space-y-4 rounded-[18px] bg-surface-outer p-3 sm:p-4">
      <div className="flex flex-wrap gap-2">
        <button onClick={onCheck} disabled={busy || ep.paused} className={btnSecondary}>
          {busy ? <Spinner /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />} Check now
        </button>
        <button onClick={onPause} disabled={busy} className={btnSecondary}>
          {ep.paused ? <Play className="h-4 w-4" aria-hidden="true" /> : <Pause className="h-4 w-4" aria-hidden="true" />} {ep.paused ? 'Resume' : 'Pause'}
        </button>
        <button onClick={onEdit} className={btnSecondary}>
          <Pencil className="h-4 w-4" aria-hidden="true" /> Edit
        </button>
        <button onClick={onRemove} className={btnDanger}>
          <Trash2 className="h-4 w-4" aria-hidden="true" /> Remove
        </button>
      </div>

      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm sm:grid-cols-3 lg:grid-cols-6">
        <Item label="Up, 24 hours" value={ep.uptime ? formatPct(ep.uptime.pct_24h) : 'no data'} />
        <Item label="Up, 7 days" value={ep.uptime ? formatPct(ep.uptime.pct_7d) : 'no data'} />
        <Item label="Up, 30 days" value={ep.uptime ? formatPct(ep.uptime.pct_30d) : 'no data'} />
        <Item label="Last answer" value={ep.last_status_code ? `HTTP ${ep.last_status_code}, expects ${ep.expected_status}` : 'none'} />
        <Item label="Last check" value={`${timeAgo(ep.last_checked_at)}, every ${formatDuration(ep.interval_sec * 1000)}`} />
        <Item label="Certificate" value={days === null ? 'none' : days < 0 ? 'expired' : `${days} days left`} />
      </dl>

      <Segmented
        label="Period"
        value={range}
        onChange={setRange}
        options={[
          { value: '24h', label: '24 hours' },
          { value: '7d', label: '7 days' },
          { value: '30d', label: '30 days' },
        ]}
      />
      {error && <Notice tone="error">{error}</Notice>}
      {data && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <div className={cardCls}>
            <h3 className="text-sm font-semibold">Availability</h3>
            <div className="mt-3">
              <UptimeBars buckets={data.buckets} label="Availability" tall />
            </div>
            <h3 className="mt-5 text-sm font-semibold">Latest outages</h3>
            {data.outages.length === 0 ? (
              <p className="mt-1 text-sm text-ink-secondary">None recorded.</p>
            ) : (
              <ul className="mt-1 max-h-56 divide-y divide-hairline overflow-y-auto">
                {data.outages.map((o) => (
                  <li key={o.started_at} className="py-2 text-sm">
                    <span className="font-medium">{new Date(o.started_at).toLocaleString()}</span>
                    <span className={o.ended_at ? 'text-ink-secondary' : 'font-semibold text-danger'}>
                      {o.ended_at ? `, for ${formatDuration(new Date(o.ended_at).getTime() - new Date(o.started_at).getTime())}` : ', still down'}
                    </span>
                    <span className="block break-words text-ink-secondary">{o.reason || 'No reason recorded'}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>
          <div className={cardCls}>
            <TimeChart title="Response time" points={latency} format={(v) => `${Math.round(v)} ms`} emptyText="No successful check in this period." />
          </div>
        </div>
      )}
    </div>
  )
}

function Item({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-ink-secondary">{label}</dt>
      <dd className="break-words font-medium">{value}</dd>
    </div>
  )
}

function EndpointForm({ endpoint, projects, onClose, onSaved }: { endpoint: APIEndpoint | null; projects: Project[]; onClose: () => void; onSaved: (text: string) => void }) {
  const [form, setForm] = useState({
    name: endpoint?.name || '',
    url: endpoint?.url || 'https://',
    method: endpoint?.method || 'GET',
    project_id: endpoint?.project_id || '',
    interval_sec: String(endpoint?.interval_sec || 60),
    expected_status: String(endpoint?.expected_status || 200),
  })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const set = (k: keyof typeof form) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setForm({ ...form, [k]: e.target.value })
  const intervals = [...new Set([30, 60, 300, 900, 3600, Number(form.interval_sec)])].sort((a, b) => a - b)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await apiFetch(endpoint ? `/api/v1/apis/${endpoint.id}` : '/api/v1/apis', {
        method: endpoint ? 'PATCH' : 'POST',
        body: JSON.stringify({ ...form, interval_sec: Number(form.interval_sec), expected_status: Number(form.expected_status) }),
      })
      onSaved(endpoint ? 'Saved.' : `${form.name} is now checked.`)
    } catch (err: any) {
      setError(err.message)
      setBusy(false)
    }
  }

  return (
    <Modal title={endpoint ? 'Edit check' : 'Add a check'} onClose={onClose}>
      <form onSubmit={submit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="Name">{(id) => <input id={id} data-autofocus required value={form.name} onChange={set('name')} placeholder="Shop checkout" className={inputCls} />}</Field>
        <Field label="Project (optional)">
          {(id) => (
            <select id={id} value={form.project_id} onChange={set('project_id')} className={inputCls}>
              <option value="">No project</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <div className="sm:col-span-2">
          <Field label="Address">{(id) => <input id={id} type="url" required value={form.url} onChange={set('url')} className={`${inputCls} font-mono`} />}</Field>
        </div>
        <Field label="Method">
          {(id) => (
            <select id={id} value={form.method} onChange={set('method')} className={inputCls}>
              {[...new Set(['GET', 'HEAD', form.method])].map((m) => (
                <option key={m}>{m}</option>
              ))}
            </select>
          )}
        </Field>
        <Field label="Expected HTTP status">
          {(id) => <input id={id} type="number" min={100} max={599} required value={form.expected_status} onChange={set('expected_status')} className={inputCls} />}
        </Field>
        <Field label="Check every">
          {(id) => (
            <select id={id} value={form.interval_sec} onChange={set('interval_sec')} className={inputCls}>
              {intervals.map((s) => (
                <option key={s} value={s}>
                  {s % 3600 === 0 ? `${s / 3600} hour` : s % 60 === 0 ? (s === 60 ? '1 minute' : `${s / 60} minutes`) : `${s} seconds`}
                </option>
              ))}
            </select>
          )}
        </Field>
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
            {busy && <Spinner />} {endpoint ? 'Save' : 'Add check'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function Routes({ metrics }: { metrics: APIMetricAggregate[] }) {
  return (
    <section className={cardCls} aria-labelledby="routes-h">
      <h2 id="routes-h" className="text-base font-semibold">
        Routes seen by the SDK (24 hours)
      </h2>
      {metrics.length === 0 ? (
        <p className="mt-2 text-sm text-ink-secondary">Nothing yet. Add the SDK from a project's SDK tab to see traffic, errors and latency per route.</p>
      ) : (
        <div className="mt-2 max-h-96 overflow-auto" tabIndex={0} role="region" aria-label="Routes">
          <table className="w-full text-left text-sm">
            <thead className="text-xs text-ink-secondary">
              <tr>
                <th className="py-1.5 pr-3 font-medium">Route</th>
                <th className="py-1.5 pr-3 text-right font-medium">Requests</th>
                <th className="py-1.5 pr-3 text-right font-medium">5xx</th>
                <th className="py-1.5 text-right font-medium">p95</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-hairline">
              {metrics.map((m) => (
                <tr key={`${m.project_id}${m.method}${m.route}`}>
                  <td className="break-all py-1.5 pr-3 font-mono text-xs">
                    <span className="font-semibold">{m.method}</span> {m.route}
                  </td>
                  <td className="py-1.5 pr-3 text-right tabular-nums">{m.total_count}</td>
                  <td className={`py-1.5 pr-3 text-right tabular-nums ${m.err_5xx > 0 ? 'font-semibold text-danger' : ''}`}>{m.err_5xx}</td>
                  <td className="whitespace-nowrap py-1.5 text-right tabular-nums">{Math.round(m.max_p95_ms)} ms</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function Errors({ errors, names, busy, onResolve }: { errors: ErrorGroup[]; names: Map<string, string>; busy: string; onResolve: (e: ErrorGroup) => void }) {
  const open = errors.filter((e) => !e.resolved_at)
  const fixed = errors.filter((e) => e.resolved_at)
  const row = (e: ErrorGroup) => (
    <li key={e.id} className="py-2">
      <div className="flex flex-wrap items-start gap-3">
        <details className="min-w-0 flex-1 basis-60">
          <summary className="cursor-pointer py-2 text-sm">
            <span className={`break-words font-semibold ${e.resolved_at ? '' : 'text-danger'}`}>{e.message}</span>
            <span className="mt-0.5 block break-all text-xs text-ink-secondary">
              {[names.get(e.project_id), `${e.method} ${e.route}`.trim(), `${e.count}x`, timeAgo(e.last_seen_at)].filter(Boolean).join(', ')}
            </span>
          </summary>
          <pre tabIndex={0} className="mt-1 max-h-72 overflow-auto rounded-[12px] bg-surface-outer p-3 font-mono text-xs">{e.stacktrace || 'No stack trace was sent.'}</pre>
        </details>
        {!e.resolved_at && (
          <button onClick={() => onResolve(e)} disabled={busy !== ''} className={btnSecondary}>
            {busy === e.id ? <Spinner /> : <Check className="h-4 w-4" aria-hidden="true" />} Fixed
          </button>
        )}
      </div>
    </li>
  )
  return (
    <section className={cardCls} aria-labelledby="errors-h">
      <h2 id="errors-h" className="text-base font-semibold">
        Errors from your apps ({open.length} open)
      </h2>
      {open.length === 0 ? <p className="mt-2 text-sm text-ink-secondary">No open error.</p> : <ul className="mt-1 divide-y divide-hairline">{open.map(row)}</ul>}
      {fixed.length > 0 && (
        <details className="mt-2 border-t border-hairline">
          <summary className="flex items-center text-sm font-medium">Fixed ({fixed.length})</summary>
          <ul className="divide-y divide-hairline">{fixed.map(row)}</ul>
        </details>
      )}
    </section>
  )
}
