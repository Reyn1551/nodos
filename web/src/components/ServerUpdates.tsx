import { useCallback, useEffect, useRef, useState } from 'react'
import { Download, RefreshCw } from 'lucide-react'
import { HostSecurityView, OSUpdateJob, UpdateScope } from '../types'
import { ApiError, apiFetch, timeAgo } from '../lib/api'
import { ConfirmModal } from './ConfirmModal'
import { btnPrimary, btnSecondary, Notice, Spinner } from './ui'

/** Packages that attackers reach first or that hold up everything else, by the name people know. */
const IMPORTANT: [RegExp, string][] = [
  [/^linux-(image|generic|virtual|modules|base)|^kernel/, 'the kernel'],
  [/^openssh/, 'SSH'],
  [/^(openssl|libssl)/, 'OpenSSL'],
  [/^(docker|containerd|runc|moby)/, 'Docker'],
  [/^sudo/, 'sudo'],
  [/^(systemd|libsystemd)/, 'systemd'],
  [/^(libc6|glibc)/, 'the C library'],
  [/^(nginx|apache2|httpd|caddy|haproxy)/, 'the web server'],
  [/^(postgresql|mysql|mariadb|redis|valkey)/, 'a database'],
]
const DOCKER = /^(docker|containerd|runc|moby)/

const SCOPE_NAME: Record<UpdateScope, string> = { refresh: 'Checking for updates', security: 'Installing security updates', all: 'Installing all updates' }
const DAY_MS = 86400000

interface ServerUpdatesProps {
  host: HostSecurityView
  canManage: boolean
  onChanged: () => void | Promise<unknown>
}

/** Pending packages of one server, with buttons to refresh the list and to install them. */
export function ServerUpdates({ host, canManage, onChanged }: ServerUpdatesProps) {
  const u = host.updates
  const online = host.status === 'online'
  const usable = canManage && online && !host.agent_outdated
  const [job, setJob] = useState<OSUpdateJob | null>(null)
  const [starting, setStarting] = useState<UpdateScope | null>(null)
  const [ask, setAsk] = useState<'security' | 'all' | null>(null)
  const [error, setError] = useState('')
  const [lost, setLost] = useState(false)
  const changed = useRef(onChanged)
  changed.current = onChanged

  const command = useCallback(
    async (action: string, args?: Record<string, string>) => {
      const res = await apiFetch<{ success: boolean; error?: string; data?: OSUpdateJob }>(`/api/v1/nodes/${host.node_id}/command`, { method: 'POST', body: JSON.stringify({ action, args }) })
      if (!res.success) throw new Error(res.error || 'The server did not accept this')
      return res.data
    },
    [host.node_id],
  )

  useEffect(() => {
    if (!usable) return
    command('os_update_status')
      .then((j) => j && setJob(j))
      .catch(() => {}) // the panel works without the last run
  }, [usable, command])

  const running = job?.state === 'running'
  useEffect(() => {
    if (!running) return
    let active = true
    let timer = 0
    const poll = async () => {
      try {
        const j = await command('os_update_status')
        if (!active) return
        setLost(false)
        if (j) setJob(j)
      } catch {
        // An update of Docker or of the agent cuts the connection for a moment, so keep asking.
        if (active) setLost(true)
      }
      if (active) timer = window.setTimeout(poll, 3000)
    }
    timer = window.setTimeout(poll, 1500)
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [running, command])

  // The agent counts again a few seconds after the update ends and sends it with its next report.
  const finished = job?.finished_at && !running ? job.finished_at : ''
  useEffect(() => {
    if (!finished || Date.now() - new Date(finished).getTime() > 120000) return
    const timers = [12000, 30000, 60000].map((ms) => setTimeout(() => void changed.current(), ms))
    return () => timers.forEach(clearTimeout)
  }, [finished])

  const start = async (scope: UpdateScope) => {
    setError('')
    setStarting(scope)
    try {
      await command('os_update_start', { scope })
      setJob({ state: 'running', scope, exit_code: 0 })
    } catch (err: any) {
      if (scope !== 'refresh') throw err // the dialog shows it
      setError(err instanceof ApiError && err.status === 503 ? 'The server is not connected, so nothing was started.' : err.message)
    } finally {
      setStarting(null)
    }
  }

  if (!u) return null
  const packages = u.security_packages || []
  const first = IMPORTANT.filter(([re]) => packages.some((p) => re.test(p))).map(([, label]) => label)
  const listAge = u.list_updated_at ? Date.now() - new Date(u.list_updated_at).getTime() : 0
  const stale = listAge > 3 * DAY_MS
  const nothing = !u.error && u.pending_total === 0
  const locked = running || starting !== null
  // A run that went well is old news after a day. One that did not stays until the next run.
  const showJob = job && job.state !== 'idle' && (job.state !== 'done' || Date.now() - new Date(job.finished_at || 0).getTime() < DAY_MS)

  return (
    <section aria-label={`Updates on ${host.name}`} className="space-y-3 rounded-[16px] border border-hairline p-3.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 flex-1 basis-64">
          <h3 className="text-sm font-semibold">
            {u.error ? 'Updates could not be counted' : nothing ? 'No update is waiting' : `${u.pending_security} security ${u.pending_security === 1 ? 'update' : 'updates'} waiting, ${u.pending_total} in total`}
          </h3>
          <p className={`break-words text-sm ${stale ? 'text-warn-ink' : 'text-ink-secondary'}`}>
            {u.error && `${u.error}. `}
            {u.list_updated_at && `The server last looked for new updates ${timeAgo(u.list_updated_at)}${stale ? ', so more may be waiting. Check again to be sure' : ''}.`}
          </p>
        </div>
        {usable && (
          <div className="flex flex-wrap gap-2">
            <button type="button" onClick={() => void start('refresh')} disabled={locked} className={btnSecondary}>
              {starting === 'refresh' ? <Spinner /> : <RefreshCw className="h-4 w-4" aria-hidden="true" />} Check again
            </button>
            {u.pending_total > 0 && (
              <button type="button" onClick={() => setAsk('all')} disabled={locked} className={btnSecondary}>
                Install all
              </button>
            )}
            {u.pending_security > 0 && (
              <button type="button" onClick={() => setAsk('security')} disabled={locked} className={btnPrimary}>
                <Download className="h-4 w-4" aria-hidden="true" /> Install security updates
              </button>
            )}
          </div>
        )}
      </div>

      {canManage && !usable && !nothing && (
        <p className="text-sm text-ink-secondary">{host.agent_outdated ? 'Update the agent first to install updates from here.' : 'The server is not connected. You can install updates here once it is back.'}</p>
      )}
      {error && (
        <Notice tone="error" onClose={() => setError('')}>
          {error}
        </Notice>
      )}
      {u.reboot_required && !running && <Notice tone="warn">An installed update only takes effect after a restart of the server.</Notice>}
      {showJob && <JobState job={job} lost={lost} />}

      {packages.length > 0 && (
        <div>
          {first.length > 0 && (
            <p className="text-sm">
              Security fixes for <span className="font-semibold">{first.length > 1 ? `${first.slice(0, -1).join(', ')} and ${first[first.length - 1]}` : first[0]}</span> are among them.
            </p>
          )}
          <details>
            <summary className="flex items-center text-sm font-medium">Packages with a security fix ({packages.length})</summary>
            <ul className="flex max-h-60 flex-wrap gap-1.5 overflow-auto" tabIndex={0} aria-label="Packages with a security fix">
              {packages.map((p) => (
                <li key={p} className="max-w-full break-all rounded-[8px] bg-surface-tile px-2 py-1 font-mono text-xs">
                  {p}
                </li>
              ))}
            </ul>
          </details>
        </div>
      )}

      <ConfirmModal
        open={ask !== null}
        title={ask === 'all' ? `Install all updates on ${host.name}?` : `Install the security updates on ${host.name}?`}
        description={`Services that get an update restart.${
          ask === 'all' || packages.some((p) => DOCKER.test(p)) ? ' If Docker is updated, every container on this server restarts, and this dashboard too if it runs there.' : ''
        } Changed configuration files stay as they are. The server itself does not restart.`}
        confirmWord={host.name}
        confirmLabel="Install"
        onCancel={() => setAsk(null)}
        onConfirm={async () => {
          await start(ask!)
          setAsk(null)
        }}
      />
    </section>
  )
}

function JobState({ job, lost }: { job: OSUpdateJob; lost: boolean }) {
  const what = job.scope ? SCOPE_NAME[job.scope] : 'Update'
  const when = job.finished_at || job.started_at
  return (
    <div className="space-y-2">
      <Notice tone={job.state === 'running' ? 'info' : job.state === 'done' ? 'ok' : 'error'}>
        {job.state === 'running' && (
          <span className="inline-flex flex-wrap items-center gap-2">
            <Spinner /> {what}
            {lost && '. The connection dropped, which is normal when Docker or the agent restarts. Still trying.'}
          </span>
        )}
        {job.state === 'done' && `${what} finished ${timeAgo(when)}.`}
        {job.state === 'failed' && `${what} failed ${timeAgo(when)} with exit code ${job.exit_code}. The end of the log says why.`}
        {job.state === 'interrupted' && `${what} stopped halfway, ${timeAgo(when)}. Start it again to finish it.`}
      </Notice>
      {job.log && (
        <details open={job.state === 'failed'}>
          <summary className="flex items-center text-sm font-medium">Log</summary>
          <pre tabIndex={0} aria-label="Update log" className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs">
            {job.log}
          </pre>
        </details>
      )}
    </div>
  )
}
