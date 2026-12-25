import { useMemo, useState } from 'react'
import { CheckCircle2, RefreshCw } from 'lucide-react'
import { AuditScorePoint, Project, ProjectAuditCheck, ProjectAuditReport } from '../../types'
import { apiFetch, timeAgo } from '../../lib/api'
import { navigate } from '../../lib/route'
import { AcceptRisk } from '../AcceptRisk'
import { TimeChart } from '../Charts'
import { btnPrimary, btnSecondary, cardCls, Notice, pillCls, SeverityPill, Spinner, Steps } from '../ui'

export function scoreTone(score?: number): string {
  if (score === undefined) return 'bg-surface-tile text-ink-secondary'
  return score >= 85 ? 'bg-ok-soft text-ok' : score >= 65 ? 'bg-warn-soft text-warn-ink' : 'bg-danger-soft text-danger'
}

/** Where in Nodos a failing check can be fixed. */
const FIX_AT: Record<string, { label: string; tab: string }> = {
  container_health: { label: 'See containers', tab: 'resources' },
  synthetic_uptime: { label: 'Set up checks', tab: 'resources' },
  db_backup: { label: 'See databases', tab: 'resources' },
  runtime_errors: { label: 'See errors', tab: 'resources' },
  deploy_hygiene: { label: 'Open secrets', tab: 'secrets' },
  live_url: { label: 'Open settings', tab: 'settings' },
  vps_health: { label: 'Open settings', tab: 'settings' },
  source_hygiene: { label: 'Open settings', tab: 'settings' },
}

interface AuditPanelProps {
  project: Project
  audit?: ProjectAuditReport | null
  trend: AuditScorePoint[]
  canManage: boolean
  onChanged: () => Promise<void>
}

export function AuditPanel({ project, audit, trend, canManage, onChanged }: AuditPanelProps) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const run = async () => {
    setBusy(true)
    setError('')
    try {
      await apiFetch(`/api/v1/projects/${project.id}/audit`, { method: 'POST' })
      await onChanged()
    } catch (err: any) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  const checks = audit?.checks || []
  const open = checks.filter((c) => c.status !== 'pass' && !c.accepted).sort((a, b) => Number(b.status === 'fail') - Number(a.status === 'fail') || Number(!!a.minor) - Number(!!b.minor))
  const accepted = checks.filter((c) => c.status !== 'pass' && c.accepted)
  const passed = checks.filter((c) => c.status === 'pass')
  const points = useMemo(() => trend.map((t) => ({ t: new Date(t.at).getTime(), v: t.score })).sort((a, b) => a.t - b.t), [trend])

  const row = (c: ProjectAuditCheck) => {
    const fix = FIX_AT[c.id]
    return (
      <li key={c.id} className="flex flex-wrap items-start gap-3 py-3.5">
        <div className="min-w-0 flex-1 basis-72">
          <p className="flex flex-wrap items-center gap-2">
            <SeverityPill severity={c.accepted ? 'info' : c.status} />
            <span className="font-semibold">{c.title}</span>
            <span className={pillCls}>{c.category}</span>
          </p>
          <p className="mt-1.5 break-words text-sm text-ink-secondary">{c.detail}</p>
          {c.fix && !c.accepted && (
            <p className="mt-1.5 break-words text-sm">
              <span className="font-semibold">How to fix:</span> <Steps text={c.fix} />
            </p>
          )}
          {c.accepted && <p className="mt-1.5 text-sm text-ink-secondary">Accepted: {c.accepted_reason}</p>}
        </div>
        <div className="flex flex-wrap gap-2">
          {fix && !c.accepted && (
            <button onClick={() => navigate('projects', project.id, fix.tab)} className={btnSecondary}>
              {fix.label}
            </button>
          )}
          {canManage && <AcceptRisk itemKey={`audit:${project.id}:${c.id}`} title={`${project.name}: ${c.title}`} accepted={!!c.accepted} onChanged={onChanged} />}
        </div>
      </li>
    )
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)]">
        <section className={`${cardCls} flex flex-col justify-between gap-4`} aria-label="Audit score">
          <div className="flex items-center gap-4">
            <div className={`flex h-20 w-20 shrink-0 flex-col items-center justify-center rounded-[20px] ${scoreTone(audit?.score)}`}>
              <span className="text-3xl font-semibold leading-none tabular-nums">{audit ? audit.score : '?'}</span>
              <span className="mt-1 text-xs font-semibold">{audit ? `Grade ${audit.grade}` : 'Not run'}</span>
            </div>
            <div className="min-w-0 text-sm">
              <p className="font-semibold">Security and reliability audit</p>
              <p className="text-ink-secondary">
                {audit
                  ? `${open.length} to fix, ${passed.length} passed${accepted.length ? `, ${accepted.length} accepted` : ''}. Checked ${timeAgo(audit.checked_at)}.`
                  : 'Checks leaked files, HTTPS, security headers, containers, backups and uptime.'}
              </p>
            </div>
          </div>
          {error && <Notice tone="error">{error}</Notice>}
          <button onClick={run} disabled={busy} className={`${btnPrimary} self-start`}>
            {busy ? <Spinner /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />} {busy ? 'Checking' : audit ? 'Check again' : 'Run the first audit'}
          </button>
        </section>
        <section className={cardCls}>
          <TimeChart title="Score over time" points={points} format={(v) => String(Math.round(v))} max={100} emptyText="The score is recorded each time the audit runs." />
        </section>
      </div>

      {audit && (
        <section className={cardCls} aria-labelledby="fix-h">
          <h3 id="fix-h" className="text-base font-semibold">
            To fix ({open.length})
          </h3>
          {open.length === 0 ? (
            <p className="mt-2 flex items-center gap-2 text-sm text-ink-secondary">
              <CheckCircle2 className="h-4 w-4 shrink-0 text-ok" aria-hidden="true" /> Nothing is open.
            </p>
          ) : (
            <ul className="divide-y divide-hairline">{open.map(row)}</ul>
          )}
          {accepted.length > 0 && (
            <details className="border-t border-hairline">
              <summary className="flex cursor-pointer items-center text-sm font-medium">Accepted risks ({accepted.length})</summary>
              <ul className="divide-y divide-hairline">{accepted.map(row)}</ul>
            </details>
          )}
          {passed.length > 0 && (
            <details className="border-t border-hairline">
              <summary className="flex cursor-pointer items-center text-sm font-medium">Passed ({passed.length})</summary>
              <ul className="grid grid-cols-1 gap-x-6 gap-y-2 pb-2 sm:grid-cols-2">
                {passed.map((c) => (
                  <li key={c.id} className="flex min-w-0 gap-2 text-sm">
                    <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-ok" aria-hidden="true" />
                    <span className="min-w-0 break-words">
                      <span className="font-medium">{c.title}</span> <span className="text-ink-secondary">{c.detail}</span>
                    </span>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </section>
      )}
    </div>
  )
}
