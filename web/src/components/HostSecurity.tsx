import { CheckCircle2, HelpCircle, TriangleAlert } from 'lucide-react'
import { HostSecurityView, SecurityFinding, SSHSource } from '../types'
import { timeAgo } from '../lib/api'
import { AcceptRisk } from './AcceptRisk'
import { ServerUpdates } from './ServerUpdates'
import { CodeBlock, Notice, SeverityPill, Steps } from './ui'

type Verdict = 'good' | 'bad' | 'unknown'

function Fact({ label, value, verdict }: { label: string; value: string; verdict: Verdict }) {
  const Icon = verdict === 'good' ? CheckCircle2 : verdict === 'bad' ? TriangleAlert : HelpCircle
  const ink = verdict === 'good' ? 'text-ok' : verdict === 'bad' ? 'text-warn-ink' : 'text-ink-micro'
  return (
    <div className="flex min-w-0 items-start gap-2 rounded-[14px] bg-surface-outer px-3 py-2.5">
      <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${ink}`} aria-hidden="true" />
      <div className="min-w-0">
        <dt className="text-xs text-ink-secondary">{label}</dt>
        <dd className="break-words text-sm font-medium">{value}</dd>
      </div>
    </div>
  )
}

/** Everything the agent found out about one server: settings, findings, open ports and SSH logins. */
export function HostSecurity({ host, canManage, onChanged }: { host: HostSecurityView; canManage: boolean; onChanged: () => void | Promise<unknown> }) {
  const s = host.snapshot
  const updateCmd = `curl -fsSL ${window.location.origin}/install.sh | sudo sh -s -- --update`

  return (
    <div className="space-y-4">
      {host.agent_outdated && (
        <div className="space-y-2 rounded-[16px] border border-warn-line bg-warn-soft p-4">
          <p className="text-sm text-warn-ink">
            Agent {host.agent_version || 'unknown'} is out of date{s ? '' : ' and cannot run these checks'}. Run this on the server to update it. It keeps its registration.
          </p>
          <CodeBlock label="Agent update command" text={updateCmd} />
        </div>
      )}

      {!s ? (
        !host.agent_outdated && <Notice tone="info">No security check has arrived yet. The agent sends one within ten minutes of connecting.</Notice>
      ) : (
        <>
          <dl className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            <Fact label="Root login over SSH" value={{ yes: 'Allowed', no: 'Blocked', 'prohibit-password': 'Key only' }[s.ssh_root_login] || 'Could not check'} verdict={s.ssh_root_login === 'yes' ? 'bad' : s.ssh_root_login === 'unknown' ? 'unknown' : 'good'} />
            <Fact label="SSH password login" value={{ yes: 'Allowed', no: 'Keys only' }[s.ssh_password_auth] || 'Could not check'} verdict={s.ssh_password_auth === 'yes' ? 'bad' : s.ssh_password_auth === 'no' ? 'good' : 'unknown'} />
            <Fact label="Firewall" value={s.firewall === 'unknown' ? 'Could not check' : `${s.firewall === 'active' ? 'On' : 'Off'}${s.firewall_detail ? `, ${s.firewall_detail}` : ''}`} verdict={s.firewall === 'active' ? 'good' : s.firewall === 'inactive' ? 'bad' : 'unknown'} />
            <Fact label="fail2ban" value={{ active: 'Running', inactive: 'Not running' }[s.fail2ban] || 'Could not check'} verdict={s.fail2ban === 'active' ? 'good' : s.fail2ban === 'inactive' ? (s.ssh_password_auth === 'no' ? 'unknown' : 'bad') : 'unknown'} />
            <Fact label="Automatic security updates" value={{ active: 'On', inactive: 'Off' }[s.auto_updates] || 'Could not check'} verdict={s.auto_updates === 'active' ? 'good' : s.auto_updates === 'inactive' ? 'bad' : 'unknown'} />
            <Fact
              label="Pending updates"
              value={!host.updates || host.updates.error ? 'Could not check' : `${host.updates.pending_security} security, ${host.updates.pending_total} in total${host.updates.reboot_required ? ', reboot needed' : ''}`}
              verdict={!host.updates || host.updates.error ? 'unknown' : host.updates.pending_security > 0 || host.updates.reboot_required ? 'bad' : 'good'}
            />
          </dl>
          <ServerUpdates key={host.node_id} host={host} canManage={canManage} onChanged={onChanged} />
          <Findings findings={host.findings} canManage={canManage} onChanged={onChanged} />
          <Ports host={host} />
          <Logins host={host} />
          <Keys host={host} />
          <p className="text-xs text-ink-secondary">
            Checked {timeAgo(s.checked_at)}.{(s.notes || []).length > 0 && ` Not everything could be checked: ${s.notes!.join(', ')}.`}
          </p>
        </>
      )}
    </div>
  )
}

function Findings({ findings, canManage, onChanged }: { findings: SecurityFinding[]; canManage: boolean; onChanged: () => void | Promise<unknown> }) {
  const open = findings.filter((f) => !f.accepted)
  const accepted = findings.filter((f) => f.accepted)
  const row = (f: SecurityFinding) => (
    <li key={f.key} className="flex flex-wrap items-start gap-3 rounded-[16px] border border-hairline bg-canvas p-3.5">
      <div className="min-w-0 flex-1 basis-60">
        <p className="flex flex-wrap items-center gap-2">
          <SeverityPill severity={f.severity} />
          <span className="break-words text-sm font-semibold">{f.title}</span>
        </p>
        <p className="mt-1.5 break-words text-sm text-ink-secondary">{f.detail}</p>
        {f.accepted ? (
          <p className="mt-1.5 break-words text-sm">
            Accepted by {f.accepted.created_by || 'an admin'} {timeAgo(f.accepted.created_at)}
            {f.accepted.until && `, until ${new Date(f.accepted.until).toLocaleDateString()}`}: {f.accepted.reason}
          </p>
        ) : (
          <p className="mt-2 break-words rounded-[12px] bg-surface-outer px-3 py-2 text-sm">
            <span className="font-semibold">How to fix: </span>
            <Steps text={f.fix} />
          </p>
        )}
      </div>
      {canManage && <AcceptRisk itemKey={f.key} title={f.title} accepted={!!f.accepted} onChanged={onChanged} />}
    </li>
  )
  return (
    <div className="space-y-2">
      {open.length === 0 ? (
        <Notice tone="ok">Nothing to fix on this server.</Notice>
      ) : (
        <ul className="space-y-2">{open.map(row)}</ul>
      )}
      {accepted.length > 0 && (
        <details className="rounded-[16px] border border-hairline px-3.5">
          <summary className="flex items-center text-sm font-medium">Accepted risks ({accepted.length})</summary>
          <ul className="space-y-2 pb-3.5">{accepted.map(row)}</ul>
        </details>
      )}
    </div>
  )
}

function Ports({ host }: { host: HostSecurityView }) {
  const ports = host.snapshot?.listening_ports || []
  if (ports.length === 0) return null
  const open = ports.filter((p) => p.public)
  const sorted = [...open, ...ports.filter((p) => !p.public)]
  return (
    <details className="rounded-[16px] border border-hairline px-3.5">
      <summary className="flex items-center text-sm font-medium">
        Listening ports ({open.length} open to the network, {ports.length - open.length} local)
      </summary>
      <div className="max-h-80 overflow-auto pb-3.5" tabIndex={0} role="region" aria-label="Listening ports">
        <table className="w-full text-left text-sm">
          <thead className="text-xs text-ink-secondary">
            <tr>
              <th className="py-1.5 pr-3 font-medium">Port</th>
              <th className="py-1.5 pr-3 font-medium">Program</th>
              <th className="py-1.5 font-medium">Reachable from</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-hairline">
            {sorted.map((p) => (
              <tr key={`${p.proto}${p.address}${p.port}`}>
                <td className="py-1.5 pr-3 font-mono">
                  {p.port}/{p.proto}
                </td>
                <td className="break-all py-1.5 pr-3">{p.process || 'unknown'}</td>
                <td className="py-1.5">{p.public ? <span className="font-semibold">Network</span> : <span className="text-ink-secondary">This server only ({p.address})</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  )
}

function Keys({ host }: { host: HostSecurityView }) {
  const s = host.snapshot
  if (!s?.ssh_keys_read) return null
  const keys = s.ssh_keys || []
  return (
    <details className="rounded-[16px] border border-hairline px-3.5">
      <summary className="flex items-center text-sm font-medium">SSH keys that can log in ({keys.length})</summary>
      <div className="space-y-2 pb-3.5">
        <p className="text-sm text-ink-secondary">
          Each key opens its account without a password. Remove one you do not recognise from <code className="font-mono text-xs">~/.ssh/authorized_keys</code> of that account. Nodos warns when a key is added.
        </p>
        {keys.length > 0 && (
          <ul className="divide-y divide-hairline">
            {keys.map((k) => (
              <li key={`${k.user} ${k.fingerprint}`} className="py-2 text-sm">
                <p className="break-words">
                  <span className="font-semibold">{k.user}</span>
                  {k.comment && <span>, {k.comment}</span>}
                  <span className="text-ink-secondary">, {k.type}</span>
                </p>
                <p className="break-all font-mono text-xs text-ink-secondary">{k.fingerprint}</p>
              </li>
            ))}
          </ul>
        )}
      </div>
    </details>
  )
}

function Logins({ host }: { host: HostSecurityView }) {
  const s = host.snapshot
  if (!s) return null
  if (!s.ssh_log_read) return <p className="text-sm text-ink-secondary">SSH logins are not shown because the agent cannot read the login log.</p>
  const list = (items: SSHSource[] | undefined, empty: string) =>
    !items || items.length === 0 ? (
      <p className="text-sm text-ink-secondary">{empty}</p>
    ) : (
      <ul className="space-y-1">
        {items.map((x) => (
          <li key={`${x.ip}${x.user}`} className="flex flex-wrap justify-between gap-x-3 text-sm">
            <span className="min-w-0 break-all">
              <span className="font-mono">{x.ip}</span>
              {x.user && <span className="text-ink-secondary"> as {x.user}</span>}
            </span>
            <span className="text-ink-secondary">
              {x.count}x, {timeAgo(x.last_at)}
            </span>
          </li>
        ))}
      </ul>
    )
  return (
    <details className="rounded-[16px] border border-hairline px-3.5">
      <summary className="flex items-center text-sm font-medium">
        SSH in the last 24 hours ({(s.accepted_logins || []).reduce((n, x) => n + x.count, 0)} logins, {s.failed_logins_24h} failed)
      </summary>
      <div className="grid grid-cols-1 gap-4 pb-3.5 lg:grid-cols-2">
        <div>
          <h4 className="mb-1.5 text-xs font-semibold text-ink-secondary">Logged in</h4>
          {list(s.accepted_logins, 'Nobody logged in.')}
        </div>
        <div>
          <h4 className="mb-1.5 text-xs font-semibold text-ink-secondary">Most failed attempts</h4>
          {list(s.failed_sources, 'No failed attempts.')}
        </div>
      </div>
    </details>
  )
}
