import { useEffect, useState } from 'react'
import { ArrowRight, ChevronDown, RefreshCw, Server } from 'lucide-react'
import { SecurityOverview } from '../types'
import { timeAgo } from '../lib/api'
import { hrefFor, navigate } from '../lib/route'
import { AcceptRisk } from '../components/AcceptRisk'
import { HostSecurity } from '../components/HostSecurity'
import { btnPrimary, btnSecondary, cardCls, Notice, PageHeader, Segmented, SeverityPill, Spinner, Steps } from '../components/ui'
import { StatusBadge } from '../components/Charts'

type Tab = 'servers' | 'projects' | 'account' | 'events'

interface SecurityPageProps {
  data: SecurityOverview | null
  tab: string
  /** A server to open first, from an inbox link. */
  focusId: string
  canManage: boolean
  onRefresh: () => Promise<void>
  onOpenAccount: () => void
}

export function SecurityPage({ data, tab: rawTab, focusId, canManage, onRefresh, onOpenAccount }: SecurityPageProps) {
  const tab: Tab = rawTab === 'projects' || rawTab === 'account' || rawTab === 'events' ? rawTab : 'servers'
  const [busy, setBusy] = useState(false)
  if (!data) return null

  const openHosts = data.hosts.reduce((n, h) => n + h.findings.filter((f) => !f.accepted && f.severity !== 'info').length, 0)
  const openProjects = data.projects.reduce((n, p) => n + (p.checks || []).filter((c) => !c.accepted).length, 0)
  const count = (n: number) => (n > 0 ? ` (${n})` : '')

  return (
    <div className="space-y-6">
      <PageHeader
        title="Security"
        actions={
          <button
            onClick={async () => {
              setBusy(true)
              await onRefresh()
              setBusy(false)
            }}
            disabled={busy}
            className={btnSecondary}
          >
            {busy ? <Spinner /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />} Refresh
          </button>
        }
      >
        How exposed your servers, projects and this dashboard are, and what to do about it.
      </PageHeader>

      <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Tile label="Critical" value={data.counts.critical || 0} tone={data.counts.critical > 0 ? 'bad' : 'plain'} />
        <Tile label="Warnings" value={data.counts.warning || 0} tone={data.counts.warning > 0 ? 'warn' : 'plain'} />
        <Tile label="Accepted risks" value={data.counts.accepted || 0} />
        <Tile label="Failed sign-ins here (24h)" value={data.account.failed_logins_24h} tone={data.account.failed_logins_24h >= 5 ? 'warn' : 'plain'} />
      </dl>

      <Segmented<Tab>
        label="Security area"
        value={tab}
        onChange={(t) => navigate('security', '', t)}
        options={[
          { value: 'servers', label: `Servers${count(openHosts)}` },
          { value: 'projects', label: `Projects${count(openProjects)}` },
          { value: 'account', label: 'Dashboard access' },
          { value: 'events', label: `Events${count((data.events || []).length)}` },
        ]}
      />

      {tab === 'servers' && <Servers data={data} focusId={focusId} canManage={canManage} onRefresh={onRefresh} />}
      {tab === 'projects' && <Projects data={data} canManage={canManage} onRefresh={onRefresh} />}
      {tab === 'account' && <Access data={data} onOpenAccount={onOpenAccount} />}
      {tab === 'events' && <Events data={data} />}
    </div>
  )
}

function Tile({ label, value, tone = 'plain' }: { label: string; value: number; tone?: 'plain' | 'warn' | 'bad' }) {
  const box = tone === 'bad' ? 'border-danger-line bg-danger-soft' : tone === 'warn' ? 'border-warn-line bg-warn-soft' : 'border-hairline bg-surface-outer'
  return (
    <div className={`flex flex-col justify-between rounded-[16px] border p-4 ${box}`}>
      <dt className="text-xs font-medium text-ink-secondary">{label}</dt>
      <dd className="mt-1 text-2xl font-semibold tabular-nums">{value}</dd>
    </div>
  )
}

function Servers({ data, focusId, canManage, onRefresh }: { data: SecurityOverview; focusId: string; canManage: boolean; onRefresh: () => Promise<void> }) {
  const worst = (h: SecurityOverview['hosts'][number]) => h.findings.reduce((n, f) => n + (f.accepted ? 0 : f.severity === 'critical' ? 100 : f.severity === 'warning' ? 1 : 0), 0)
  const hosts = [...data.hosts].sort((a, b) => worst(b) - worst(a) || a.name.localeCompare(b.name))
  const [open, setOpen] = useState<Set<string>>(() => new Set([focusId || hosts[0]?.node_id || '']))

  useEffect(() => {
    if (!focusId) return
    setOpen((prev) => new Set(prev).add(focusId))
    document.getElementById(`host-${focusId}`)?.scrollIntoView({ block: 'start' })
  }, [focusId])

  if (hosts.length === 0) return <Notice tone="info">No server is connected yet. Once one is, its SSH settings, firewall, open ports and logins are checked here.</Notice>
  return (
    <ul className="space-y-3">
      {hosts.map((h) => {
        const isOpen = open.has(h.node_id)
        const crit = h.findings.filter((f) => !f.accepted && f.severity === 'critical').length
        const warn = h.findings.filter((f) => !f.accepted && f.severity === 'warning').length
        return (
          <li key={h.node_id} id={`host-${h.node_id}`} className={`${cardCls} scroll-mt-40`}>
            <button
              type="button"
              aria-expanded={isOpen}
              onClick={() => setOpen((prev) => { const next = new Set(prev); if (!next.delete(h.node_id)) next.add(h.node_id); return next })}
              className="flex w-full flex-wrap items-center gap-2.5 rounded-[12px] text-left transition hover:bg-surface-tile"
            >
              <Server className="h-4 w-4 shrink-0 text-ink-secondary" aria-hidden="true" />
              <span className="min-w-0 break-words text-base font-semibold">{h.name}</span>
              <StatusBadge status={h.status} />
              {crit > 0 && <span className="text-sm font-semibold text-danger">{crit} critical</span>}
              {warn > 0 && <span className="text-sm font-semibold text-warn-ink">{warn} {warn === 1 ? 'warning' : 'warnings'}</span>}
              {crit + warn === 0 && <span className="text-sm text-ink-secondary">{h.snapshot ? 'Nothing to fix' : 'Not checked yet'}</span>}
              <ChevronDown className={`ml-auto h-4 w-4 shrink-0 transition ${isOpen ? 'rotate-180' : ''}`} aria-hidden="true" />
            </button>
            {isOpen && (
              <div className="mt-4">
                <HostSecurity host={h} canManage={canManage} onChanged={onRefresh} />
              </div>
            )}
          </li>
        )
      })}
    </ul>
  )
}

function Projects({ data, canManage, onRefresh }: { data: SecurityOverview; canManage: boolean; onRefresh: () => Promise<void> }) {
  if (data.projects.length === 0) return <Notice tone="info">No project is registered yet.</Notice>
  const openCount = (p: SecurityOverview['projects'][number]) => (p.checks || []).filter((c) => !c.accepted).length
  const sorted = [...data.projects].sort((a, b) => openCount(b) - openCount(a) || a.name.localeCompare(b.name))
  return (
    <ul className="space-y-3">
      {sorted.map((p) => (
        <li key={p.project_id} className={cardCls}>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0 flex-1 basis-48">
              <p className="break-words text-base font-semibold">{p.name}</p>
              <p className="text-sm text-ink-secondary">
                {p.last_audit_at
                  ? `${p.passed} security ${p.passed === 1 ? 'check' : 'checks'} passed, ${openCount(p)} open. Score ${p.score} of 100, checked ${timeAgo(p.last_audit_at)}.`
                  : 'Not audited yet. Open the project and run an audit.'}
              </p>
            </div>
            <a href={hrefFor('projects', p.project_id)} className={btnSecondary}>
              Open project <ArrowRight className="h-4 w-4" aria-hidden="true" />
            </a>
          </div>
          {(p.checks || []).length > 0 && (
            <ul className="mt-3 space-y-2">
              {(p.checks || []).map((c) => (
                <li key={c.id} className="flex flex-wrap items-start gap-3 rounded-[16px] bg-surface-outer p-3.5">
                  <div className="min-w-0 flex-1 basis-60">
                    <p className="flex flex-wrap items-center gap-2">
                      <SeverityPill severity={c.accepted ? 'info' : c.status} />
                      <span className="break-words text-sm font-semibold">{c.title}</span>
                    </p>
                    <p className="mt-1.5 break-words text-sm text-ink-secondary">{c.detail}</p>
                    {c.accepted ? (
                      <p className="mt-1.5 break-words text-sm">Accepted: {c.accepted_reason}</p>
                    ) : (
                      c.fix && (
                        <p className="mt-1.5 break-words text-sm">
                          <span className="font-semibold">How to fix: </span>
                          <Steps text={c.fix} />
                        </p>
                      )
                    )}
                  </div>
                  {canManage && <AcceptRisk itemKey={`audit:${p.project_id}:${c.id}`} title={`${p.name}: ${c.title}`} accepted={!!c.accepted} onChanged={onRefresh} />}
                </li>
              ))}
            </ul>
          )}
        </li>
      ))}
    </ul>
  )
}

function Access({ data, onOpenAccount }: { data: SecurityOverview; onOpenAccount: () => void }) {
  const a = data.account
  const rows: { ok: boolean; title: string; text: string }[] = [
    { ok: !a.weak_password, title: 'Password', text: a.weak_password ? 'An admin still uses the published default password. Change it now.' : 'No admin uses the default password.' },
    { ok: a.two_factor, title: 'Two-step sign-in', text: a.two_factor ? 'On for your account.' : 'Off for your account. Anyone with your password can control every server.' },
    ...(a.two_factor ? [{ ok: a.recovery_codes_left > 2, title: 'Recovery codes', text: `${a.recovery_codes_left} left. Each one signs you in once without your phone.` }] : []),
    { ok: a.sessions <= 3, title: 'Open sessions', text: `Your account is signed in at ${a.sessions} ${a.sessions === 1 ? 'place' : 'places'}.` },
    { ok: a.failed_logins_24h < 5, title: 'Failed sign-ins', text: `${a.failed_logins_24h} in the last 24 hours. Five wrong passwords lock that address out for 15 minutes.` },
  ]
  return (
    <div className={cardCls}>
      <ul className="divide-y divide-hairline">
        {rows.map((r) => (
          <li key={r.title} className="flex flex-wrap items-center gap-3 py-3">
            <span className={`w-24 shrink-0 text-sm font-semibold ${r.ok ? 'text-ok' : 'text-warn-ink'}`}>{r.ok ? 'Good' : 'Look at this'}</span>
            <span className="min-w-0 flex-1 basis-48 text-sm">
              <span className="font-semibold">{r.title}.</span> <span className="text-ink-secondary">{r.text}</span>
            </span>
          </li>
        ))}
      </ul>
      <div className="mt-3 flex flex-wrap gap-2">
        <button onClick={onOpenAccount} className={btnPrimary}>
          Open account settings
        </button>
        <a href={hrefFor('alerts', '', 'audit')} className={btnSecondary}>
          Read the audit log
        </a>
      </div>
    </div>
  )
}

function Events({ data }: { data: SecurityOverview }) {
  const events = data.events || []
  if (events.length === 0) return <Notice tone="ok">Nothing unusual. New SSH login addresses, newly opened ports, and sign-ins to this dashboard from a new address appear here.</Notice>
  return (
    <ol className="space-y-2">
      {events.map((e) => (
        <li key={e.id} className={`${cardCls} flex flex-wrap items-start gap-3`}>
          <div className="min-w-0 flex-1 basis-60">
            <p className="flex flex-wrap items-center gap-2">
              <SeverityPill severity={e.severity} />
              <span className="break-words text-sm font-semibold">{e.title}</span>
            </p>
            <p className="mt-1 break-words text-sm text-ink-secondary">{e.detail}</p>
            <p className="mt-1 text-xs text-ink-secondary">
              <time dateTime={e.created_at} title={new Date(e.created_at).toLocaleString()}>
                {timeAgo(e.created_at)}
              </time>
              {e.node_name && ` on ${e.node_name}`}
            </p>
          </div>
          {e.node_id && (
            <a href={hrefFor('security', e.node_id)} className={btnSecondary}>
              See server
            </a>
          )}
        </li>
      ))}
    </ol>
  )
}
