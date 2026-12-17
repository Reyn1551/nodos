import { useEffect, useState } from 'react'
import { Globe, Plus, Trash2, X, Radar, FolderGit2 } from 'lucide-react'
import { APIEndpoint, APIMetricAggregate, ErrorGroup, Project } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { StatusBadge } from '../components/Charts'

interface ApisPageProps {
  projects: Project[]
}

export function ApisPage({ projects }: ApisPageProps) {
  const [endpoints, setEndpoints] = useState<APIEndpoint[]>([])
  const [metrics, setMetrics] = useState<APIMetricAggregate[]>([])
  const [errors, setErrors] = useState<ErrorGroup[]>([])
  const [expandedErr, setExpandedErr] = useState<string | null>(null)
  const [projectFilter, setProjectFilter] = useState<string>('all')

  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [projectId, setProjectId] = useState('')
  const [apiErr, setApiErr] = useState('')
  const [discoverMsg, setDiscoverMsg] = useState('')
  const [discoveringId, setDiscoveringId] = useState<string>('')

  const loadAll = async () => {
    const [eRes, mRes, errRes] = await Promise.all([
      apiFetch<{ items: APIEndpoint[] }>('/api/v1/apis'),
      apiFetch<{ items: APIMetricAggregate[] }>('/api/v1/apis/metrics'),
      apiFetch<{ items: ErrorGroup[] }>('/api/v1/errors'),
    ])
    setEndpoints(eRes.items || [])
    setMetrics(mRes.items || [])
    setErrors(errRes.items || [])
  }

  useEffect(() => {
    loadAll().catch(() => {})
  }, [])

  const addEndpoint = async (e: React.FormEvent) => {
    e.preventDefault()
    setApiErr('')
    try {
      await apiFetch('/api/v1/apis', {
        method: 'POST',
        body: JSON.stringify({ name, url, project_id: projectId, interval_sec: 30, expected_status: 200 }),
      })
      setName('')
      setUrl('')
      await loadAll()
    } catch (err: any) {
      setApiErr(err?.message || 'Failed to add endpoint')
    }
  }

  const removeEndpoint = async (id: string) => {
    setApiErr('')
    try {
      await apiFetch(`/api/v1/apis/${id}`, { method: 'DELETE' })
      await loadAll()
    } catch (err: any) {
      setApiErr(err?.message || 'Failed to remove endpoint')
    }
  }

  const discoverProject = async (pid: string, label: string) => {
    setApiErr('')
    setDiscoverMsg('')
    setDiscoveringId(pid)
    try {
      const res = await apiFetch<{ added_count: number; total_count: number }>(
        `/api/v1/projects/${pid}/discover-apis`,
        { method: 'POST' }
      )
      setDiscoverMsg(`${label}: added ${res.added_count} endpoint(s) (${res.total_count} monitored).`)
      await loadAll()
    } catch (err: any) {
      setApiErr(err?.message || `Failed to scan ${label}`)
    } finally {
      setDiscoveringId('')
    }
  }

  const discoverAllProjects = async () => {
    const targets = projects.filter((p) => p.app_url)
    if (targets.length === 0) {
      setApiErr('Set Live App URL on at least one project first so Nodos can discover its endpoints.')
      return
    }
    setApiErr('')
    setDiscoverMsg('')
    setDiscoveringId('all')
    let totalAdded = 0
    try {
      for (const p of targets) {
        const res = await apiFetch<{ added_count: number }>(
          `/api/v1/projects/${p.id}/discover-apis`,
          { method: 'POST' }
        )
        totalAdded += res.added_count || 0
      }
      setDiscoverMsg(`Scanned ${targets.length} project(s): added ${totalAdded} new endpoint(s).`)
      await loadAll()
    } catch (err: any) {
      setApiErr(err?.message || 'Failed to auto-detect all projects')
    } finally {
      setDiscoveringId('')
    }
  }

  const projectMap = new Map(projects.map((p) => [p.id, p]))
  const grouped = new Map<string, APIEndpoint[]>()
  for (const ep of endpoints) {
    const key = ep.project_id || 'unassigned'
    if (projectFilter !== 'all' && key !== projectFilter) continue
    const list = grouped.get(key) || []
    list.push(ep)
    grouped.set(key, list)
  }
  if (projectFilter === 'all') {
    for (const p of projects) {
      if (!grouped.has(p.id)) grouped.set(p.id, [])
    }
  } else if (projectFilter !== 'unassigned' && !grouped.has(projectFilter)) {
    grouped.set(projectFilter, [])
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-medium tracking-tight text-ink-primary sm:text-3xl">
            API & Service Monitor
          </h1>
          <p className="text-sm text-ink-secondary">
            Auto-discovered endpoints organized by project, SSL checks, and SDK route latency.
          </p>
        </div>
        <button
          onClick={discoverAllProjects}
          disabled={discoveringId !== ''}
          className="inline-flex items-center gap-2 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110 disabled:opacity-50"
        >
          <Radar className={`h-3.5 w-3.5 ${discoveringId === 'all' ? 'animate-spin' : ''}`} />
          {discoveringId === 'all' ? 'Auto-Detecting...' : 'Auto-Detect All Projects'}
        </button>
      </div>

      {apiErr && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {apiErr}
        </div>
      )}
      {discoverMsg && (
        <div className="rounded-[16px] bg-emerald/15 px-4 py-3 text-xs font-medium text-[#1b7a46]">
          {discoverMsg}
        </div>
      )}

      {/* Add synthetic check manually */}
      <form
        onSubmit={addEndpoint}
        className="flex flex-wrap items-center gap-3 rounded-[24px] border border-hairline bg-surface-outer p-4 sm:p-5"
      >
        <Globe className="hidden h-4 w-4 text-vermilion sm:block" />
        <input
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Endpoint Label (e.g. Auth Health)"
          className="w-full rounded-[14px] bg-canvas px-3.5 py-2 text-xs sm:w-48"
        />
        <input
          required
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://api.example.com/health"
          className="min-w-[200px] flex-1 rounded-[14px] bg-canvas px-3.5 py-2 font-mono text-xs"
        />
        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="w-full rounded-[14px] bg-canvas px-3.5 py-2 text-xs sm:w-auto"
        >
          <option value="">Optional Project</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <button
          type="submit"
          className="inline-flex items-center gap-1 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
        >
          <Plus className="h-3.5 w-3.5" /> Add Check
        </button>
      </form>

      {/* Auto-Organized Project Filter Bar */}
      <div className="no-scrollbar flex max-w-full items-center gap-1.5 overflow-x-auto rounded-full bg-surface-tile p-1 text-xs font-medium">
        <button
          onClick={() => setProjectFilter('all')}
          className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
            projectFilter === 'all' ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
          }`}
        >
          All Projects ({endpoints.length})
        </button>
        {projects.map((p) => {
          const cnt = endpoints.filter((e) => e.project_id === p.id).length
          return (
            <button
              key={p.id}
              onClick={() => setProjectFilter(p.id)}
              className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                projectFilter === p.id ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
              }`}
            >
              {p.name} ({cnt})
            </button>
          )
        })}
        {endpoints.some((e) => !e.project_id) && (
          <button
            onClick={() => setProjectFilter('unassigned')}
            className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
              projectFilter === 'unassigned' ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
            }`}
          >
            Unassigned ({endpoints.filter((e) => !e.project_id).length})
          </button>
        )}
      </div>

      {/* Auto-Organized Project Endpoint Groups */}
      <div className="space-y-4">
        {Array.from(grouped.entries()).map(([key, list]) => {
          const proj = key !== 'unassigned' ? projectMap.get(key) : undefined
          const healthyCnt = list.filter((e) => e.status === 'healthy').length
          return (
            <div key={key} className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 shadow-card-float sm:p-5">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <FolderGit2 className="h-4 w-4 shrink-0 text-vermilion" />
                  <h2 className="truncate text-base font-semibold text-ink-primary">
                    {proj ? proj.name : 'Unassigned Checks'}
                  </h2>
                  {proj?.project_type === 'static' && (
                    <span className="rounded-full bg-surface-tile px-2.5 py-0.5 text-[11px] font-medium text-ink-primary">
                      Static / Edge
                    </span>
                  )}
                  <span className="rounded-full bg-surface-outer px-2.5 py-0.5 font-mono text-[11px] text-ink-secondary">
                    {healthyCnt}/{list.length} healthy
                  </span>
                </div>
                {proj && proj.app_url && (
                  <button
                    onClick={() => discoverProject(proj.id, proj.name)}
                    disabled={discoveringId !== ''}
                    className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-surface-outer px-3 py-1.5 text-xs font-medium text-ink-primary hover:bg-surface-tile disabled:opacity-50"
                  >
                    <Radar className={`h-3.5 w-3.5 text-vermilion ${discoveringId === proj.id ? 'animate-spin' : ''}`} />
                    {discoveringId === proj.id ? 'Scanning...' : 'Auto-Detect'}
                  </button>
                )}
              </div>

              {list.length === 0 ? (
                <p className="mt-3 text-xs text-ink-secondary">
                  {proj?.app_url
                    ? `No endpoints registered yet for ${proj.name}. Click Auto-Detect to scan ${proj.app_url}.`
                    : 'No endpoints linked to this project yet.'}
                </p>
              ) : (
                <>
                  {/* Mobile cards (< sm) */}
                  <div className="mt-3 space-y-2 sm:hidden">
                    {list.map((ep) => (
                      <div key={ep.id} className="rounded-[14px] bg-surface-outer p-3 text-xs">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate font-semibold text-ink-primary">{ep.name}</span>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <StatusBadge status={ep.status} />
                            <button
                              onClick={() => removeEndpoint(ep.id)}
                              className="rounded p-1 text-ink-micro hover:text-vermilion"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>
                        <div className="mt-1 break-all font-mono text-[11px] text-ink-secondary">
                          {ep.method} {ep.url}
                        </div>
                        <div className="mt-1.5 flex items-center gap-3 font-mono text-[11px] text-ink-micro">
                          <span>HTTP {ep.last_status_code || '-'}</span>
                          <span>{ep.last_latency_ms.toFixed(1)} ms</span>
                          <span>SSL {ep.ssl_expires_at ? new Date(ep.ssl_expires_at).toLocaleDateString() : 'N/A'}</span>
                        </div>
                      </div>
                    ))}
                  </div>

                  {/* Desktop table (sm+) */}
                  <div className="mt-3 hidden overflow-x-auto sm:block">
                    <table className="w-full text-left text-xs">
                      <thead className="border-b border-hairline text-ink-micro">
                        <tr>
                          <th className="py-2.5 pr-3">Name</th>
                          <th className="py-2.5 pr-3">URL</th>
                          <th className="py-2.5 pr-3">Status</th>
                          <th className="py-2.5 pr-3">HTTP</th>
                          <th className="py-2.5 pr-3">Latency</th>
                          <th className="py-2.5 pr-3">SSL Expiry</th>
                          <th className="py-2.5 text-right">Remove</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-hairline">
                        {list.map((ep) => (
                          <tr key={ep.id}>
                            <td className="whitespace-nowrap py-2.5 pr-3 font-semibold">{ep.name}</td>
                            <td className="max-w-[300px] truncate py-2.5 pr-3 font-mono text-ink-secondary" title={ep.url}>
                              {ep.url}
                            </td>
                            <td className="whitespace-nowrap py-2.5 pr-3">
                              <StatusBadge status={ep.status} />
                            </td>
                            <td className="whitespace-nowrap py-2.5 pr-3 font-mono">{ep.last_status_code || '-'}</td>
                            <td className="whitespace-nowrap py-2.5 pr-3 font-mono">{ep.last_latency_ms.toFixed(1)} ms</td>
                            <td className="whitespace-nowrap py-2.5 pr-3 font-mono text-ink-micro">
                              {ep.ssl_expires_at ? new Date(ep.ssl_expires_at).toLocaleDateString() : 'N/A'}
                            </td>
                            <td className="py-2.5 text-right">
                              <button
                                onClick={() => removeEndpoint(ep.id)}
                                className="rounded p-1 text-ink-micro hover:text-vermilion"
                              >
                                <Trash2 className="h-3.5 w-3.5" />
                              </button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </>
              )}
            </div>
          )
        })}
      </div>

      {/* SDK Route APM & Error Groups */}
      <div className="grid gap-5 lg:grid-cols-2">
        <div className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5">
          <h2 className="text-base font-semibold">SDK Route Latency Matrix (24h)</h2>
          <div className="mt-3 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-hairline text-ink-micro">
                <tr>
                  <th className="py-2 pr-2">Route</th>
                  <th className="py-2 pr-2 text-right">Requests</th>
                  <th className="py-2 pr-2 text-right">5xx</th>
                  <th className="py-2 text-right">P95</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-hairline font-mono">
                {metrics.length === 0 ? (
                  <tr>
                    <td colSpan={4} className="py-6 text-center font-sans text-ink-secondary">
                      Integrate @nodos/sdk or nodos-go to stream live route percentiles.
                    </td>
                  </tr>
                ) : (
                  metrics.map((m, idx) => (
                    <tr key={idx}>
                      <td className="py-2 pr-2">
                        <span className="mr-1.5 rounded bg-surface-tile px-1.5 py-0.5 text-xs font-medium text-ink-primary">
                          {m.method}
                        </span>
                        {m.route}
                      </td>
                      <td className="py-2 pr-2 text-right">{m.total_count}</td>
                      <td className="py-2 pr-2 text-right text-vermilion">{m.err_5xx}</td>
                      <td className="py-2 text-right font-semibold">{m.max_p95_ms.toFixed(1)} ms</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5">
          <h2 className="text-base font-semibold">Grouped Error Stacktraces</h2>
          <div className="mt-3 space-y-2.5">
            {errors.length === 0 ? (
              <p className="py-6 text-center text-xs text-ink-secondary">
                Zero unhandled 5xx exceptions reported by connected project SDKs.
              </p>
            ) : (
              errors.map((err) => {
                const open = expandedErr === err.id
                return (
                  <div key={err.id} className="rounded-[16px] bg-surface-outer p-3.5 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="truncate font-semibold text-vermilion">{err.message}</div>
                        <div className="truncate font-mono text-[11px] text-ink-micro">
                          {err.method} {err.route} · {err.count}x · {timeAgo(err.last_seen_at)}
                        </div>
                      </div>
                      <button
                        onClick={() => setExpandedErr(open ? null : err.id)}
                        className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-canvas"
                      >
                        {open ? <X className="h-3.5 w-3.5" /> : <Plus className="h-3.5 w-3.5" />}
                      </button>
                    </div>
                    {open && (
                      <pre className="mt-3 overflow-auto rounded-[12px] border border-hairline bg-canvas p-3 font-mono text-[11px] text-ink-primary">
                        {err.stacktrace || 'No stacktrace captured.'}
                      </pre>
                    )}
                  </div>
                )
              })
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
