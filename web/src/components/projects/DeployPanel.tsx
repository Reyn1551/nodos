import { useEffect, useRef, useState } from 'react'
import { Loader2, Rocket, RotateCcw } from 'lucide-react'
import { Deployment, Project } from '../../types'
import { apiFetch, timeAgo } from '../../lib/api'
import { StatusBadge } from '../Charts'
import { TerminalPanel } from '../TerminalPanel'

interface DeployPanelProps {
  project: Project
  deployments: Deployment[]
  onChanged: () => void
}

const focusRing = 'focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion'
const inputCls = `mt-1 min-h-11 w-full rounded-[12px] border border-hairline bg-surface-tile px-3 font-mono text-sm text-ink-primary ${focusRing}`
const SHA_RE = /^[0-9a-f]{7,40}$/i
const POLL_MS = 2000

const STATUS_TEXT: Record<string, string> = {
  running: 'Deploying',
  succeeded: 'Deployed and healthy',
  failed: 'Failed',
  rolled_back: 'Rolled back automatically',
}

function short(sha?: string) {
  return sha ? sha.slice(0, 12) : ''
}

export function DeployPanel({ project, deployments, onChanged }: DeployPanelProps) {
  const [branch, setBranch] = useState(project.branch || '')
  const [commit, setCommit] = useState('')
  const [active, setActive] = useState<Deployment | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const pollRef = useRef<number | null>(null)

  const deployable = project.project_type !== 'static' && !!project.compose_path && project.node_ids.length > 0
  const running = busy || active?.status === 'running'
  const commitBad = commit.trim() !== '' && !SHA_RE.test(commit.trim())
  const previousGood = deployments.find((d) => d.status === 'succeeded' && SHA_RE.test(d.commit_sha) && d.commit_sha !== project.active_commit)

  useEffect(() => {
    setBranch(project.branch || '')
    setActive(null)
    setErr('')
  }, [project.id, project.branch])

  useEffect(() => () => {
    if (pollRef.current !== null) window.clearTimeout(pollRef.current)
  }, [])

  // A deploy runs in the background on the server: poll until it leaves "running".
  const poll = (id: string) => {
    pollRef.current = window.setTimeout(async () => {
      try {
        const res = await apiFetch<{ deployment: Deployment }>(`/api/v1/deployments/${id}`)
        setActive(res.deployment)
        if (res.deployment.status === 'running') {
          poll(id)
        } else {
          pollRef.current = null
          onChanged()
        }
      } catch (e: any) {
        setErr(`Lost track of the deployment: ${e?.message || 'request failed'}. It keeps running on the server; reload to see the result.`)
        pollRef.current = null
      }
    }, POLL_MS)
  }

  const start = async (body: Record<string, unknown>) => {
    setErr('')
    setBusy(true)
    try {
      const res = await apiFetch<{ deployment: Deployment }>(`/api/v1/projects/${project.id}/deploy`, {
        method: 'POST',
        body: JSON.stringify(body),
      })
      setActive(res.deployment)
      setCommit('')
      onChanged()
      poll(res.deployment.id)
    } catch (e: any) {
      setErr(e?.message || 'Deploy failed to start')
    } finally {
      setBusy(false)
    }
  }

  const deploy = (e: React.FormEvent) => {
    e.preventDefault()
    if (commitBad) return
    void start({ branch: branch.trim() || undefined, commit_sha: commit.trim() || undefined })
  }

  return (
    <div className="space-y-4">
      {!deployable && (
        <div className="rounded-[16px] border border-warn-line bg-warn-soft px-4 py-3 text-sm text-warn-ink">
          {project.project_type === 'static'
            ? 'Static projects are deployed by their hosting provider. Nodos only monitors them.'
            : 'Set the VPS and the docker-compose.yml path on the Settings tab before deploying.'}
        </div>
      )}

      <form onSubmit={deploy} className="grid grid-cols-1 gap-3 rounded-[24px] bg-canvas p-5 md:grid-cols-[1fr_1fr_auto]">
        <div>
          <label htmlFor="dp-branch" className="text-xs font-medium text-ink-secondary">
            Branch
          </label>
          <input id="dp-branch" value={branch} onChange={(e) => setBranch(e.target.value)} placeholder="main" disabled={running} className={inputCls} />
        </div>
        <div>
          <label htmlFor="dp-commit" className="text-xs font-medium text-ink-secondary">
            Commit (optional, latest of the branch when empty)
          </label>
          <input
            id="dp-commit"
            value={commit}
            onChange={(e) => setCommit(e.target.value)}
            placeholder="a1b2c3d"
            disabled={running}
            aria-invalid={commitBad}
            aria-describedby={commitBad ? 'dp-commit-err' : undefined}
            className={`${inputCls} aria-[invalid=true]:border-danger`}
          />
          {commitBad && (
            <p id="dp-commit-err" className="mt-1 text-xs text-danger">
              Use a commit hash (7 to 40 hex characters).
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <button
            type="submit"
            disabled={!deployable || running || commitBad}
            className={`inline-flex min-h-11 items-center gap-2 rounded-[12px] bg-vermilion px-5 text-sm font-semibold text-white transition hover:brightness-90 active:scale-95 disabled:cursor-not-allowed disabled:opacity-60 ${focusRing}`}
          >
            {running ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Rocket className="h-4 w-4" aria-hidden="true" />}
            {running ? 'Deploying' : 'Deploy'}
          </button>
          <button
            type="button"
            onClick={() => void start({ rollback: true })}
            disabled={!deployable || running || !previousGood}
            title={previousGood ? `Back to ${short(previousGood.commit_sha)}` : 'No earlier healthy deploy with a known commit'}
            className={`inline-flex min-h-11 items-center gap-2 rounded-[12px] border border-hairline bg-canvas px-4 text-sm font-medium text-ink-primary transition hover:bg-surface-outer active:scale-95 disabled:cursor-not-allowed disabled:opacity-60 ${focusRing}`}
          >
            <RotateCcw className="h-4 w-4" aria-hidden="true" />
            Roll back
          </button>
        </div>
        <p className="text-xs text-ink-secondary md:col-span-3">
          After the deploy, Nodos checks {project.app_url || 'the app URL (set it on the Settings tab)'} and rolls back to the previous commit by itself if
          the app does not answer. You get a message on your notification channel either way.
        </p>
      </form>

      {err && (
        <div role="alert" className="rounded-[16px] border border-danger-line bg-danger-soft px-4 py-3 text-sm text-danger">
          {err}
        </div>
      )}

      {active && (
        <div className="space-y-3" aria-live="polite">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <StatusBadge status={active.status} />
            <span className="font-medium text-ink-primary">{STATUS_TEXT[active.status] || active.status}</span>
            {active.commit_sha && <span className="font-mono text-ink-secondary">{short(active.commit_sha)}</span>}
            {active.status === 'running' && <Loader2 className="h-4 w-4 animate-spin text-ink-secondary" aria-hidden="true" />}
          </div>
          {active.build_log && <TerminalPanel title="Deploy output" output={active.build_log} />}
        </div>
      )}

      <div className="rounded-[24px] bg-canvas p-4 sm:p-5">
        <h3 className="text-sm font-semibold">Deployment history</h3>
        <ul className="mt-3 space-y-2">
          {deployments.length === 0 ? (
            <li className="text-sm text-ink-secondary">No deployments yet.</li>
          ) : (
            deployments.map((d) => {
              const canRedeploy = d.status === 'succeeded' && SHA_RE.test(d.commit_sha) && d.commit_sha !== project.active_commit
              return (
                <li key={d.id} className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-4 py-3 text-sm">
                  <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                    <StatusBadge status={d.status} />
                    <span className="font-mono font-semibold">{short(d.commit_sha) || 'unknown commit'}</span>
                    {d.kind && d.kind !== 'deploy' && <span className="rounded-full bg-surface-tile px-2 py-0.5 text-xs text-ink-secondary">{d.kind}</span>}
                    {d.commit_sha && d.commit_sha === project.active_commit && <span className="text-xs font-semibold text-ok">live now</span>}
                    <span className="text-xs text-ink-micro">
                      by {d.triggered_by} · {timeAgo(d.created_at)}
                    </span>
                  </div>
                  <div className="flex gap-2">
                    <button
                      onClick={() => setActive(d)}
                      className={`min-h-11 rounded-[10px] border border-hairline bg-canvas px-3 text-sm font-medium text-ink-primary transition hover:bg-surface-tile ${focusRing}`}
                    >
                      Log
                    </button>
                    {canRedeploy && (
                      <button
                        onClick={() => void start({ rollback: true, commit_sha: d.commit_sha })}
                        disabled={!deployable || running}
                        className={`inline-flex min-h-11 items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-3 text-sm font-medium text-ink-primary transition hover:bg-surface-tile disabled:cursor-not-allowed disabled:opacity-60 ${focusRing}`}
                      >
                        <RotateCcw className="h-4 w-4" aria-hidden="true" /> Go back to this
                      </button>
                    )}
                  </div>
                </li>
              )
            })
          )}
        </ul>
      </div>
    </div>
  )
}
