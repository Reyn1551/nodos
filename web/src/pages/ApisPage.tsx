import { useEffect, useState } from 'react'
import { Globe, Plus, Trash2, X } from 'lucide-react'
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

  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [projectId, setProjectId] = useState('')
  const [apiErr, setApiErr] = useState('')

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

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
          API & Service Monitor
        </h1>
        <p className="text-sm text-ink-secondary">
          Synthetic HTTP/SSL uptime checks combined with SDK route latency percentiles and error grouping.
        </p>
      </div>

      {apiErr && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {apiErr}
        </div>
      )}

      {/* Add synthetic check */}
      <form
        onSubmit={addEndpoint}
        className="flex flex-wrap items-center gap-3 rounded-[24px] border border-hairline bg-surface-outer p-5"
      >
        <Globe className="h-4 w-4 text-vermilion" />
        <input
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Endpoint Label (e.g. Auth Health)"
          className="w-48 rounded-[14px] bg-canvas px-3.5 py-2 text-xs"
        />
        <input
          required
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://api.example.com/health"
          className="flex-1 rounded-[14px] bg-canvas px-3.5 py-2 font-mono text-xs"
        />
        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="rounded-[14px] bg-canvas px-3.5 py-2 text-xs"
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

      {/* Synthetic Uptime Table */}
      <div className="rounded-[24px] border border-hairline bg-canvas p-5 shadow-card-float">
        <h2 className="text-base font-semibold">Synthetic Uptime & SSL Certificates</h2>
        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-hairline text-ink-micro">
              <tr>
                <th className="py-2.5">Name</th>
                <th className="py-2.5">URL</th>
                <th className="py-2.5">Status</th>
                <th className="py-2.5">HTTP</th>
                <th className="py-2.5">Latency</th>
                <th className="py-2.5">SSL Expiry</th>
                <th className="py-2.5 text-right">Remove</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-hairline">
              {endpoints.length === 0 ? (
                <tr>
                  <td colSpan={7} className="py-6 text-center text-ink-secondary">
                    No synthetic checks configured yet.
                  </td>
                </tr>
              ) : (
                endpoints.map((ep) => (
                  <tr key={ep.id}>
                    <td className="py-2.5 font-semibold">{ep.name}</td>
                    <td className="py-2.5 font-mono text-ink-secondary">{ep.url}</td>
                    <td className="py-2.5">
                      <StatusBadge status={ep.status} />
                    </td>
                    <td className="py-2.5 font-mono">{ep.last_status_code || '-'}</td>
                    <td className="py-2.5 font-mono">{ep.last_latency_ms.toFixed(1)} ms</td>
                    <td className="py-2.5 font-mono text-ink-micro">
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
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* SDK Route APM & Error Groups */}
      <div className="grid gap-5 lg:grid-cols-2">
        <div className="rounded-[24px] border border-hairline bg-canvas p-5">
          <h2 className="text-base font-semibold">SDK Route Latency Matrix (24h)</h2>
          <div className="mt-3 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-hairline text-ink-micro">
                <tr>
                  <th className="py-2">Route</th>
                  <th className="py-2 text-right">Requests</th>
                  <th className="py-2 text-right">5xx</th>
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
                      <td className="py-2">
                        <span className="mr-1.5 rounded bg-surface-tile px-1.5 py-0.5 text-xs font-medium text-ink-primary">
                          {m.method}
                        </span>
                        {m.route}
                      </td>
                      <td className="py-2 text-right">{m.total_count}</td>
                      <td className="py-2 text-right text-vermilion">{m.err_5xx}</td>
                      <td className="py-2 text-right font-semibold">{m.max_p95_ms.toFixed(1)} ms</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div className="rounded-[24px] border border-hairline bg-canvas p-5">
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
                      <div>
                        <div className="font-semibold text-vermilion">{err.message}</div>
                        <div className="font-mono text-[11px] text-ink-micro">
                          {err.method} {err.route} · {err.count}x · {timeAgo(err.last_seen_at)}
                        </div>
                      </div>
                      <button
                        onClick={() => setExpandedErr(open ? null : err.id)}
                        className="flex h-7 w-7 items-center justify-center rounded-full bg-canvas"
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
