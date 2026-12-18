import { AlertTriangle, ArrowRight, CheckCircle2, Info, Loader2, RefreshCw, ShieldAlert } from 'lucide-react'
import { InboxItem, InboxPayload, PageKey } from '../types'
import { timeAgo } from '../lib/api'

interface InboxPageProps {
  inbox: InboxPayload | null
  loading: boolean
  error: string
  onRefresh: () => void
  onNavigate: (page: PageKey) => void
  onOpenSecurity: () => void
}

const focusRing = 'focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion'

const SEVERITY_STYLE: Record<string, { label: string; box: string; icon: typeof AlertTriangle }> = {
  critical: { label: 'Fix now', box: 'border-danger-line bg-danger-soft text-danger', icon: ShieldAlert },
  warning: { label: 'Soon', box: 'border-warn-line bg-warn-soft text-warn-ink', icon: AlertTriangle },
  info: { label: 'When you have time', box: 'border-hairline bg-surface-outer text-ink-secondary', icon: Info },
}

const PAGE_LABEL: Record<string, string> = {
  settings: 'Open Settings',
  account: 'Open Account Security',
  vps: 'Open VPS Fleet',
  alerts: 'Open Alerts',
  databases: 'Open Databases',
  docker: 'Open Docker',
  projects: 'Open Projects',
}

export function InboxPage({ inbox, loading, error, onRefresh, onNavigate, onOpenSecurity }: InboxPageProps) {
  const items = inbox?.items || []
  const s = inbox?.summary

  const go = (it: InboxItem) => {
    if (it.page === 'account') onOpenSecurity()
    else onNavigate(it.page as PageKey)
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">Inbox</h1>
          <p className="max-w-2xl text-sm text-ink-secondary">
            Everything that needs a person, worst first. Each item says what to do. When this list is empty, your servers,
            backups and deploys are fine.
          </p>
        </div>
        <button
          onClick={onRefresh}
          disabled={loading}
          className={`inline-flex min-h-11 items-center gap-2 rounded-[12px] bg-surface-outer px-4 text-sm font-medium text-ink-primary transition hover:bg-surface-tile active:scale-95 disabled:cursor-not-allowed disabled:opacity-60 ${focusRing}`}
        >
          {loading ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />}
          {loading ? 'Checking' : 'Check again'}
        </button>
      </div>

      {error && (
        <div role="alert" className="rounded-[16px] border border-danger-line bg-danger-soft px-4 py-3 text-sm text-danger">
          Could not load the inbox: {error}
        </div>
      )}

      {s && (
        <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <Stat label="VPS online" value={`${s.nodes_online} / ${s.nodes_total}`} warn={s.nodes_online < s.nodes_total} />
          <Stat label="Open incidents" value={String(s.open_incidents)} warn={s.open_incidents > 0} />
          <Stat
            label="Databases backed up (36h)"
            value={`${s.databases_backed_up_36h} / ${s.databases_total}`}
            warn={s.databases_backed_up_36h < s.databases_total}
          />
          <Stat label="Failed backups (24h)" value={String(s.backups_failed_24h)} warn={s.backups_failed_24h > 0} />
        </dl>
      )}

      {!inbox && loading && (
        <div className="flex items-center gap-2 rounded-[20px] border border-hairline bg-surface-outer p-6 text-sm text-ink-secondary">
          <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> Checking servers, backups and deploys
        </div>
      )}

      {inbox && items.length === 0 && (
        <div className="flex items-start gap-3 rounded-[20px] border border-hairline bg-ok-soft p-6 text-sm text-ink-primary">
          <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0 text-emerald" aria-hidden="true" />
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
            <li key={it.id} className="rounded-[20px] border border-hairline bg-canvas p-4 sm:p-5">
              <div className="flex flex-wrap items-start gap-3">
                <span className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-semibold ${st.box}`}>
                  <Icon className="h-3.5 w-3.5" aria-hidden="true" />
                  {st.label}
                </span>
                <div className="min-w-0 flex-1">
                  <p className="break-words text-base font-semibold text-ink-primary">{it.title}</p>
                  {it.detail && <p className="mt-1 break-words text-sm text-ink-secondary">{it.detail}</p>}
                  {it.fix && (
                    <p className="mt-2 break-words rounded-[12px] bg-surface-outer px-3 py-2 text-sm text-ink-primary">
                      <span className="font-semibold">What to do: </span>
                      {it.fix}
                    </p>
                  )}
                  {it.since && <p className="mt-2 text-xs text-ink-micro">Since {timeAgo(it.since)}</p>}
                </div>
                {it.page && PAGE_LABEL[it.page] && (
                  <button
                    onClick={() => go(it)}
                    className={`inline-flex min-h-11 shrink-0 items-center gap-1.5 rounded-[12px] border border-hairline px-3 text-sm font-medium text-ink-primary transition hover:bg-surface-outer active:scale-95 ${focusRing}`}
                  >
                    {PAGE_LABEL[it.page]}
                    <ArrowRight className="h-4 w-4" aria-hidden="true" />
                  </button>
                )}
              </div>
            </li>
          )
        })}
      </ul>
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
