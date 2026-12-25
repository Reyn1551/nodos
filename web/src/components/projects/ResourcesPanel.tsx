import { ReactNode, useState } from 'react'
import { Database, Link2, Radar, Unlink } from 'lucide-react'
import { APIEndpoint, APIMetricAggregate, ContainerRecord, DatabaseRecord, ErrorGroup, Project } from '../../types'
import { apiFetch, formatBytes, timeAgo } from '../../lib/api'
import { hrefFor } from '../../lib/route'
import { formatPct, StatusBadge, UptimeBars } from '../Charts'
import { DatabaseBackups } from '../DatabaseBackups'
import { btnSecondary, cardCls, Notice, Spinner, Tone } from '../ui'

interface ResourcesPanelProps {
  project: Project
  endpoints: APIEndpoint[]
  containers: ContainerRecord[]
  databases: DatabaseRecord[]
  errors: ErrorGroup[]
  metrics: APIMetricAggregate[]
  onChanged: () => Promise<void>
}

/** What belongs to a project: uptime checks, containers, databases and runtime errors. */
export function ResourcesPanel({ project, endpoints, containers, databases, errors, metrics, onChanged }: ResourcesPanelProps) {
  const isStatic = project.project_type === 'static'
  const openErrors = errors.filter((e) => !e.resolved_at)
  return (
    <div className="space-y-4">
      <Section
        title="Uptime checks"
        count={endpoints.length}
        action="Find checks"
        icon={<Radar className="h-4 w-4" aria-hidden="true" />}
        onAction={async () => {
          const r = await apiFetch<{ added_count: number; total_count: number }>(`/api/v1/projects/${project.id}/discover-apis`, { method: 'POST' })
          await onChanged()
          return `${r.added_count} added, ${r.total_count} in total.`
        }}
        empty="No address is checked yet. Nodos can find them from the live address, OpenAPI file and sitemap."
      >
        {endpoints.map((ep) => (
          <li key={ep.id} className="grid grid-cols-1 items-center gap-x-4 gap-y-2 py-3 sm:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_auto]">
            <a href={hrefFor('apis', ep.id)} className="flex min-h-11 min-w-0 flex-col justify-center hover:underline">
              <span className="block truncate text-sm font-semibold">{ep.name}</span>
              <span className="block truncate font-mono text-xs text-ink-secondary">{ep.url}</span>
            </a>
            <div className="min-w-0">{ep.uptime && <UptimeBars buckets={ep.uptime.bars} label={`${ep.name}, last 24 hours`} />}</div>
            <span className="flex flex-wrap items-center gap-2 text-xs sm:min-w-44 sm:justify-end">
              <StatusBadge status={ep.paused ? 'paused' : ep.status} />
              {ep.uptime && <span className="font-mono">{formatPct(ep.uptime.pct_24h)}</span>}
              {ep.last_latency_ms > 0 && <span className="font-mono text-ink-secondary">{Math.round(ep.last_latency_ms)} ms</span>}
            </span>
          </li>
        ))}
      </Section>

      {!isStatic && (
        <Section
          title="Containers"
          count={containers.length}
          action="Match containers"
          icon={<Link2 className="h-4 w-4" aria-hidden="true" />}
          onAction={async () => {
            const r = await apiFetch<{ linked_count: number; total_count: number }>(`/api/v1/projects/${project.id}/auto-link-docker`, { method: 'POST' })
            await onChanged()
            return `${r.linked_count} matched, ${r.total_count} in total.`
          }}
          empty="No container is linked. Nodos can match them by name and Compose project."
        >
          {containers.map((c) => (
            <ContainerRow key={c.id} container={c} onChanged={onChanged} />
          ))}
        </Section>
      )}

      {(!isStatic || databases.length > 0) && (
        <Section
          title="Databases"
          count={databases.length}
          action="Find databases"
          icon={<Database className="h-4 w-4" aria-hidden="true" />}
          onAction={async () => {
            const r = await apiFetch<{ added_count: number; total_count: number }>(`/api/v1/projects/${project.id}/discover-databases`, { method: 'POST' })
            await onChanged()
            return `${r.added_count} added, ${r.total_count} in total.`
          }}
          empty="No database is linked. Nodos can find Postgres, MySQL, MariaDB, Redis and MongoDB containers."
        >
          {databases.map((db) => (
            <DatabaseRow key={db.id} db={db} onChanged={onChanged} />
          ))}
        </Section>
      )}

      <section className={cardCls}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-base font-semibold">Errors and traffic</h3>
          <a href={hrefFor('apis')} className="inline-flex min-h-11 items-center text-sm font-semibold text-accent hover:underline">
            All errors
          </a>
        </div>
        {openErrors.length === 0 && metrics.length === 0 && <p className="text-sm text-ink-secondary">Nothing was reported. The SDK tab shows how to send errors and traffic.</p>}
        {openErrors.length > 0 && (
          <ul className="divide-y divide-hairline">
            {openErrors.slice(0, 5).map((e) => (
              <li key={e.id} className="py-2.5 text-sm">
                <p className="break-words font-semibold text-danger">{e.message}</p>
                <p className="break-all text-xs text-ink-secondary">
                  {e.method} {e.route}, {e.count}x, {timeAgo(e.last_seen_at)}
                </p>
              </li>
            ))}
          </ul>
        )}
        {metrics.length > 0 && (
          <ul className="divide-y divide-hairline border-t border-hairline">
            {metrics.slice(0, 5).map((m) => (
              <li key={`${m.method}${m.route}`} className="flex flex-wrap justify-between gap-2 py-2.5 font-mono text-xs">
                <span className="break-all">
                  {m.method} {m.route}
                </span>
                <span className="text-ink-secondary">
                  {m.total_count} requests, {m.err_5xx} failed, p95 {Math.round(m.max_p95_ms)} ms
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

function Section({ title, count, action, icon, onAction, empty, children }: { title: string; count: number; action: string; icon: ReactNode; onAction: () => Promise<string>; empty: string; children: ReactNode }) {
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  return (
    <section className={cardCls} aria-label={title}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-base font-semibold">
          {title} ({count})
        </h3>
        <button
          type="button"
          disabled={busy}
          onClick={async () => {
            setBusy(true)
            setMsg(null)
            try {
              setMsg({ tone: 'ok', text: await onAction() })
            } catch (err: any) {
              setMsg({ tone: 'error', text: err.message })
            } finally {
              setBusy(false)
            }
          }}
          className={btnSecondary}
        >
          {busy ? <Spinner /> : icon} {action}
        </button>
      </div>
      {msg && (
        <div className="mt-2">
          <Notice tone={msg.tone} onClose={() => setMsg(null)}>
            {msg.text}
          </Notice>
        </div>
      )}
      {count === 0 ? <p className="mt-1 text-sm text-ink-secondary">{empty}</p> : <ul className="mt-1 divide-y divide-hairline">{children}</ul>}
    </section>
  )
}

function ContainerRow({ container: c, onChanged }: { container: ContainerRecord; onChanged: () => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  return (
    <li className="flex flex-wrap items-center gap-3 py-2.5">
      <a href={hrefFor('docker', c.id)} className="flex min-h-11 min-w-0 flex-1 basis-52 flex-col justify-center hover:underline">
        <span className="block truncate text-sm font-semibold">{c.name}</span>
        <span className="block truncate font-mono text-xs text-ink-secondary">{c.image}</span>
      </a>
      <span className="flex flex-wrap items-center gap-2 text-xs">
        <StatusBadge status={c.state} />
        <span className="font-mono">
          {c.cpu_pct.toFixed(1)}%, {c.mem_used_mb.toFixed(0)} MB
        </span>
        {c.restarts > 0 && <span className="text-warn-ink">{c.restarts} restarts</span>}
      </span>
      <button
        type="button"
        disabled={busy}
        aria-label={`Unlink ${c.name} from this project`}
        onClick={async () => {
          setBusy(true)
          setError('')
          try {
            await apiFetch(`/api/v1/docker/containers/${c.id}/project`, { method: 'PATCH', body: JSON.stringify({ project_id: '' }) })
            await onChanged()
          } catch (err: any) {
            setError(err.message)
          } finally {
            setBusy(false)
          }
        }}
        className={btnSecondary}
      >
        {busy ? <Spinner /> : <Unlink className="h-4 w-4" aria-hidden="true" />} Unlink
      </button>
      {error && <p className="w-full text-xs text-danger">{error}</p>}
    </li>
  )
}

function DatabaseRow({ db, onChanged }: { db: DatabaseRecord; onChanged: () => Promise<void> }) {
  const [open, setOpen] = useState(false)
  return (
    <li className="py-2.5">
      <div className="flex flex-wrap items-center gap-3">
        <a href={hrefFor('databases', db.id)} className="flex min-h-11 min-w-0 flex-1 basis-52 flex-col justify-center hover:underline">
          <span className="block truncate text-sm font-semibold">{db.name}</span>
          <span className="block truncate font-mono text-xs text-ink-secondary">
            {db.engine}, {db.db_name}, {formatBytes(db.size_bytes)}
          </span>
        </a>
        <span className="flex flex-wrap items-center gap-2 text-xs">
          <StatusBadge status={db.status} />
          <span className={db.last_backup_at ? 'text-ink-secondary' : 'font-semibold text-warn-ink'}>{db.last_backup_at ? `backed up ${timeAgo(db.last_backup_at)}` : 'never backed up'}</span>
        </span>
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className={btnSecondary}>
          {open ? 'Close' : 'Backups'}
        </button>
      </div>
      {open && (
        <div className="mt-3 rounded-[18px] bg-surface-outer p-3 sm:p-4">
          <DatabaseBackups db={db} onChanged={() => void onChanged()} />
        </div>
      )}
    </li>
  )
}
