import { useState } from 'react'
import { AlertTriangle, ArrowRight, BellOff, CheckCircle2, Info, RefreshCw, RotateCcw, ShieldAlert } from 'lucide-react'
import { InboxItem, InboxPayload, PageKey } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { navigate } from '../lib/route'
import { btnSecondary, Notice, PageHeader, Spinner, Steps } from '../components/ui'

interface InboxPageProps {
  inbox: InboxPayload | null
  loading: boolean
  onRefresh: () => Promise<void>
  onOpenAccount: () => void
}

const HIDE_DAYS = 7

const SEVERITY_STYLE: Record<string, { label: string; box: string; icon: typeof AlertTriangle }> = {
  critical: { label: 'Fix now', box: 'border-danger-line bg-danger-soft text-danger', icon: ShieldAlert },
  warning: { label: 'Soon', box: 'border-warn-line bg-warn-soft text-warn-ink', icon: AlertTriangle },
  info: { label: 'When you have time', box: 'border-hairline bg-surface-outer text-ink-secondary', icon: Info },
}

const PAGE_LABEL: Record<string, string> = {
  settings: 'Open Settings',
  account: 'Open your account',
  security: 'Open Security',
  vps: 'Open VPS',
  alerts: 'Open Alerts',
  databases: 'Open database',
  docker: 'Open Docker',
  projects: 'Open project',
}

export function InboxPage({ inbox, loading, onRefresh, onOpenAccount }: InboxPageProps) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const items = inbox?.items || []
  const hidden = inbox?.hidden || []
  const s = inbox?.summary

  const go = (it: InboxItem) => {
    if (it.page === 'account') onOpenAccount()
    else navigate(it.page as PageKey, it.page === 'alerts' ? '' : it.target_id)
  }

  const act = async (it: InboxItem, path: string, body: object) => {
    setBusy(it.id)
    setError('')
    try {
      await apiFetch(path, { method: 'POST', body: JSON.stringify({ key: `inbox:${it.id}`, ...body }) })
      await onRefresh()
    } catch (err: any) {
      setError(err.message)
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Inbox"
        actions={
          <button onClick={() => void onRefresh()} disabled={loading} className={btnSecondary}>
            {loading ? <Spinner /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />}
            {loading ? 'Checking' : 'Check again'}
          </button>
        }
      >
        Everything that needs a person, worst first, with what to do about it. When this list is empty, your servers, backups and deploys are fine.
      </PageHeader>

      {error && <Notice tone="error">{error}</Notice>}

      {s && (
        <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <Stat label="VPS online" value={`${s.nodes_online} / ${s.nodes_total}`} warn={s.nodes_online < s.nodes_total} />
          <Stat label="Open incidents" value={String(s.open_incidents)} warn={s.open_incidents > 0} />
          <Stat label="Databases backed up (36h)" value={`${s.databases_backed_up_36h} / ${s.databases_total}`} warn={s.databases_backed_up_36h < s.databases_total} />
          <Stat label="Failed backups (24h)" value={String(s.backups_failed_24h)} warn={s.backups_failed_24h > 0} />
        </dl>
      )}

      {inbox && items.length === 0 && (
        <div className="flex items-start gap-3 rounded-[20px] border border-hairline bg-ok-soft p-6 text-sm">
          <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0 text-ok" aria-hidden="true" />
          <div>
            <p className="font-semibold">Nothing needs you right now.</p>
            <p className="text-ink-secondary">Nodos keeps checking every minute and tells your notification channel when that changes.</p>
          </div>
        </div>
      )}

      <ul className="space-y-3">
        {items.map((it) => {
          const st = SEVERITY_STYLE[it.severity] || SEVERITY_STYLE.info
          const Icon = st.icon
          return (
            <li key={it.id} className="flex flex-wrap items-start gap-3 rounded-[20px] border border-hairline bg-canvas p-4 sm:p-5">
              <span className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-semibold ${st.box}`}>
                <Icon className="h-3.5 w-3.5" aria-hidden="true" />
                {st.label}
              </span>
              <div className="min-w-0 flex-1 basis-64">
                <p className="break-words text-base font-semibold">{it.title}</p>
                {it.detail && <p className="mt-1 break-words text-sm text-ink-secondary">{it.detail}</p>}
                {it.fix && (
                  <p className="mt-2 break-words rounded-[12px] bg-surface-outer px-3 py-2 text-sm">
                    <span className="font-semibold">What to do: </span>
                    <Steps text={it.fix} />
                  </p>
                )}
                {it.since && <p className="mt-2 text-xs text-ink-micro">Since {timeAgo(it.since)}</p>}
              </div>
              <div className="flex flex-wrap gap-2">
                {it.dismissible && (
                  <button onClick={() => void act(it, '/api/v1/dismissals', { days: HIDE_DAYS })} disabled={busy !== ''} title={`Bring it back after ${HIDE_DAYS} days`} className={btnSecondary}>
                    {busy === it.id ? <Spinner /> : <BellOff className="h-4 w-4" aria-hidden="true" />} Hide {HIDE_DAYS} days
                  </button>
                )}
                {it.page && PAGE_LABEL[it.page] && (
                  <button onClick={() => go(it)} className={btnSecondary}>
                    {PAGE_LABEL[it.page]}
                    <ArrowRight className="h-4 w-4" aria-hidden="true" />
                  </button>
                )}
              </div>
            </li>
          )
        })}
      </ul>

      {hidden.length > 0 && (
        <details className="rounded-[20px] border border-hairline px-4 sm:px-5">
          <summary className="flex items-center text-sm font-medium">Hidden for now ({hidden.length})</summary>
          <ul className="divide-y divide-hairline pb-3">
            {hidden.map((it) => (
              <li key={it.id} className="flex flex-wrap items-center gap-3 py-2">
                <span className="min-w-0 flex-1 basis-48 break-words text-sm">{it.title}</span>
                <button onClick={() => void act(it, '/api/v1/dismissals/restore', {})} disabled={busy !== ''} className={btnSecondary}>
                  {busy === it.id ? <Spinner /> : <RotateCcw className="h-4 w-4" aria-hidden="true" />} Show again
                </button>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

function Stat({ label, value, warn }: { label: string; value: string; warn: boolean }) {
  return (
    <div className={`rounded-[16px] border p-4 ${warn ? 'border-warn-line bg-warn-soft' : 'border-hairline bg-surface-outer'}`}>
      <dt className="text-xs font-medium text-ink-secondary">{label}</dt>
      <dd className="mt-1 text-2xl font-semibold tabular-nums text-ink-primary">{value}</dd>
    </div>
  )
}
