import { useEffect, useState } from 'react'
import { FolderGit2, KeyRound, Rocket, Eye, EyeOff, Plus, RotateCcw } from 'lucide-react'
import { Deployment, Project, SecretEntry, VPSNode } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'

interface ProjectsPageProps {
  projects: Project[]
  nodes: VPSNode[]
  onRefresh: () => void
}

export function ProjectsPage({ projects, nodes, onRefresh }: ProjectsPageProps) {
  const [selectedId, setSelectedId] = useState<string>(projects[0]?.id || '')
  const [detail, setDetail] = useState<{
    project: Project
    deployments: Deployment[]
  } | null>(null)
  const [secrets, setSecrets] = useState<SecretEntry[]>([])
  const [revealSecrets, setRevealSecrets] = useState(false)
  const [tab, setTab] = useState<'topology' | 'deploy' | 'secrets' | 'sdk'>('topology')

  // Create modal state
  const [showCreate, setShowCreate] = useState(false)
  const [newName, setNewName] = useState('')
  const [newRepo, setNewRepo] = useState('')
  const [newNode, setNewNode] = useState('')
  const [newContainers, setNewContainers] = useState('')
  const [createdKey, setCreatedKey] = useState('')

  // Secret form
  const [secKey, setSecKey] = useState('')
  const [secVal, setSecVal] = useState('')

  // Deploy form
  const [commitInput, setCommitInput] = useState('')
  const [deployLog, setDeployLog] = useState('')

  // Manifest sync
  const [manifestText, setManifestText] = useState('')
  const [syncMsg, setSyncMsg] = useState('')
  const [actionErr, setActionErr] = useState('')

  useEffect(() => {
    if (!selectedId && projects.length > 0) setSelectedId(projects[0].id)
  }, [projects, selectedId])

  const loadDetail = async (pid: string, reveal = revealSecrets) => {
    if (!pid) return
    const res = await apiFetch<{ project: Project; deployments: Deployment[] }>(
      `/api/v1/projects/${pid}`
    )
    setDetail(res)
    setManifestText(JSON.stringify(res.project.manifest || {}, null, 2))
    const sRes = await apiFetch<{ items: SecretEntry[] }>(
      `/api/v1/projects/${pid}/secrets${reveal ? '?reveal=1' : ''}`
    )
    setSecrets(sRes.items || [])
  }

  useEffect(() => {
    if (selectedId) {
      loadDetail(selectedId, revealSecrets).catch(() => {})
    }
  }, [selectedId, revealSecrets])

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    setActionErr('')
    const containers = newContainers
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
    try {
      const res = await apiFetch<{ project: Project; ingest_key: string }>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify({
          name: newName,
          repo_url: newRepo,
          node_ids: newNode ? [newNode] : [],
          containers,
        }),
      })
      setCreatedKey(res.ingest_key)
      setSelectedId(res.project.id)
      setNewName('')
      setNewRepo('')
      setNewContainers('')
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to register project')
    }
  }

  const handleDeploy = async (rollbackCommit?: string) => {
    if (!detail) return
    setActionErr('')
    try {
      const res = await apiFetch<{ deployment: Deployment }>(
        `/api/v1/projects/${detail.project.id}/deploy`,
        {
          method: 'POST',
          body: JSON.stringify({
            commit_sha: rollbackCommit || commitInput || undefined,
            rollback: !!rollbackCommit,
          }),
        }
      )
      setDeployLog(res.deployment.build_log)
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Deployment failed')
    }
  }

  const handleSaveSecret = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!detail || !secKey.trim()) return
    setActionErr('')
    try {
      await apiFetch(`/api/v1/projects/${detail.project.id}/secrets`, {
        method: 'PUT',
        body: JSON.stringify({
          environment: detail.project.environment,
          key_name: secKey.trim(),
          value: secVal,
        }),
      })
      setSecKey('')
      setSecVal('')
      await loadDetail(detail.project.id)
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to save secret')
    }
  }

  const handleSyncManifest = async () => {
    if (!detail) return
    setSyncMsg('')
    try {
      const parsed = JSON.parse(manifestText)
      await apiFetch(`/api/v1/projects/${detail.project.id}/sync-manifest`, {
        method: 'POST',
        body: JSON.stringify(parsed),
      })
      setSyncMsg('Manifest nodos.json synced and validated.')
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setSyncMsg('Error: ' + err.message)
    }
  }

  return (
    <div className="space-y-6">
      {actionErr && !showCreate && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {actionErr}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            Project Hub <span className="text-ink-display-muted">({projects.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Mandatory nodos.json integration gate, Git deployments, encrypted Secrets Vault, and SDK onboarding.
          </p>
        </div>
        <button
          onClick={() => {
            setCreatedKey('')
            setActionErr('')
            setShowCreate(true)
          }}
          className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
        >
          <Plus className="h-3.5 w-3.5" /> Register Project
        </button>
      </div>

      {/* Project list strip */}
      <div className="grid gap-4 md:grid-cols-3">
        {projects.map((p) => (
          <div
            key={p.id}
            onClick={() => setSelectedId(p.id)}
            className={`cursor-pointer rounded-[24px] border p-5 transition ${
              selectedId === p.id
                ? 'border-dark-base bg-canvas shadow-card-float'
                : 'border-hairline bg-canvas hover:border-ink-micro'
            }`}
          >
            <div className="flex items-start justify-between gap-2">
              <div>
                <div className="text-base font-semibold">{p.name}</div>
                <div className="font-mono text-xs text-ink-micro">{p.id}</div>
              </div>
              <StatusBadge status={p.compliance_status} />
            </div>
            <div className="mt-3 flex items-center gap-2 text-xs text-ink-secondary">
              <span className="rounded-full bg-surface-tile px-2.5 py-0.5">{p.environment}</span>
              <span className="font-mono">{p.active_commit.slice(0, 7) || 'init'}</span>
              <span className="ml-auto text-ink-micro">{timeAgo(p.last_heartbeat_at)}</span>
            </div>
          </div>
        ))}
      </div>

      {/* Project detail */}
      {detail && (
        <div className="rounded-[32px] border border-hairline bg-surface-outer p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div>
              <div className="flex items-center gap-2.5">
                <FolderGit2 className="h-5 w-5 text-vermilion" />
                <h2 className="text-2xl font-semibold">{detail.project.name}</h2>
                <StatusBadge status={detail.project.compliance_status} />
              </div>
              <p className="mt-1 font-mono text-xs text-ink-secondary">
                {detail.project.repo_url || 'No Git URL'} · Key prefix: {detail.project.ingest_key_prefix}
              </p>
            </div>

            <div className="flex flex-wrap rounded-full bg-surface-tile p-1 text-xs font-medium">
              {(
                [
                  ['topology', 'Topology & nodos.json'],
                  ['deploy', 'Deploy & Rollback'],
                  ['secrets', 'Secrets Vault'],
                  ['sdk', 'SDK Snippets'],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  onClick={() => setTab(k)}
                  className={`rounded-full px-3.5 py-1.5 transition ${
                    tab === k
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary hover:text-ink-primary'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          {tab === 'topology' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <div className="rounded-[24px] bg-graph-paper border border-hairline p-5">
                <h3 className="text-sm font-semibold">Linked Infrastructure Map</h3>
                <div className="mt-4 space-y-3 text-xs">
                  <div className="rounded-[16px] bg-canvas p-3.5 border border-hairline">
                    <div className="text-ink-micro">Source & Commit</div>
                    <div className="mt-1 font-mono font-semibold">
                      {detail.project.branch} @ {detail.project.active_commit}
                    </div>
                  </div>
                  <div className="rounded-[16px] bg-canvas p-3.5 border border-hairline">
                    <div className="text-ink-micro">Target VPS Nodes</div>
                    <div className="mt-1 font-mono">
                      {detail.project.node_ids?.length
                        ? detail.project.node_ids.join(', ')
                        : 'None linked'}
                    </div>
                  </div>
                  <div className="rounded-[16px] bg-canvas p-3.5 border border-hairline">
                    <div className="text-ink-micro">Mapped Containers</div>
                    <div className="mt-1 font-mono">
                      {detail.project.containers?.length
                        ? detail.project.containers.join(', ')
                        : 'None mapped'}
                    </div>
                  </div>
                </div>
              </div>

              <div className="rounded-[24px] bg-canvas p-5">
                <div className="flex items-center justify-between">
                  <h3 className="text-sm font-semibold">nodos.json Manifest</h3>
                  <button
                    onClick={handleSyncManifest}
                    className="rounded-[12px] bg-vermilion px-3.5 py-1.5 text-xs font-semibold text-white transition hover:brightness-110"
                  >
                    Validate & Sync
                  </button>
                </div>
                <textarea
                  value={manifestText}
                  onChange={(e) => setManifestText(e.target.value)}
                  rows={12}
                  className="mt-3 w-full rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary focus:outline-2 focus:outline-vermilion"
                />
                {syncMsg && <p className="mt-2 text-xs font-medium text-emerald">{syncMsg}</p>}
              </div>
            </div>
          )}

          {tab === 'deploy' && (
            <div className="mt-6 space-y-5">
              <div className="flex flex-wrap items-center gap-3 rounded-[24px] bg-canvas p-5">
                <input
                  value={commitInput}
                  onChange={(e) => setCommitInput(e.target.value)}
                  placeholder="Optional commit SHA or tag (leave empty for HEAD)"
                  className="flex-1 rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-xs focus:outline-2 focus:outline-vermilion"
                />
                <button
                  onClick={() => handleDeploy()}
                  className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-5 py-2.5 text-xs font-semibold text-white"
                >
                  <Rocket className="h-3.5 w-3.5" /> Trigger Deploy
                </button>
              </div>

              {deployLog && <TerminalPanel title="Latest Deploy Output" output={deployLog} />}

              <div className="rounded-[24px] bg-canvas p-5">
                <h3 className="text-sm font-semibold">Deployment History</h3>
                <div className="mt-3 space-y-2">
                  {detail.deployments.length === 0 ? (
                    <p className="text-xs text-ink-secondary">No deployments recorded yet.</p>
                  ) : (
                    detail.deployments.map((d) => (
                      <div
                        key={d.id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-4 py-3 text-xs"
                      >
                        <div className="flex items-center gap-3">
                          <StatusBadge status={d.status} />
                          <span className="font-mono font-semibold">{d.commit_sha}</span>
                          <span className="text-ink-micro">
                            by {d.triggered_by} · {timeAgo(d.created_at)}
                          </span>
                        </div>
                        <button
                          onClick={() => handleDeploy(d.commit_sha)}
                          className="inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-3 py-1 font-medium text-ink-primary hover:bg-surface-tile"
                        >
                          <RotateCcw className="h-3 w-3" /> Rollback to this
                        </button>
                      </div>
                    ))
                  )}
                </div>
              </div>
            </div>
          )}

          {tab === 'secrets' && (
            <div className="mt-6 space-y-5">
              <form
                onSubmit={handleSaveSecret}
                className="flex flex-wrap items-center gap-3 rounded-[24px] bg-canvas p-5"
              >
                <KeyRound className="h-4 w-4 text-vermilion" />
                <input
                  value={secKey}
                  onChange={(e) => setSecKey(e.target.value)}
                  placeholder="KEY_NAME (e.g. DATABASE_URL)"
                  className="w-56 rounded-[14px] bg-surface-tile px-3.5 py-2 font-mono text-xs"
                />
                <input
                  value={secVal}
                  onChange={(e) => setSecVal(e.target.value)}
                  placeholder="Secret value (encrypted with AES-256-GCM)"
                  className="flex-1 rounded-[14px] bg-surface-tile px-3.5 py-2 font-mono text-xs"
                />
                <button
                  type="submit"
                  className="rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110"
                >
                  Save Secret
                </button>
                <button
                  type="button"
                  onClick={() => setRevealSecrets(!revealSecrets)}
                  className="inline-flex items-center gap-1 rounded-[14px] bg-surface-tile px-3.5 py-2 text-xs font-medium"
                >
                  {revealSecrets ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  {revealSecrets ? 'Mask' : 'Reveal'}
                </button>
              </form>

              <div className="rounded-[24px] bg-canvas p-5">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-hairline text-ink-micro">
                    <tr>
                      <th className="py-2">Key</th>
                      <th className="py-2">Value</th>
                      <th className="py-2">Ver</th>
                      <th className="py-2">Updated</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-hairline font-mono">
                    {secrets.map((s) => (
                      <tr key={s.id}>
                        <td className="py-2.5 font-semibold">{s.key_name}</td>
                        <td className="py-2.5 text-ink-secondary">
                          {revealSecrets ? s.plain_value : s.masked_value}
                        </td>
                        <td className="py-2.5">v{s.version}</td>
                        <td className="py-2.5 text-ink-micro">{timeAgo(s.updated_at)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          {tab === 'sdk' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <TerminalPanel
                title="Go SDK Integration (net/http)"
                subtitle="github.com/reynboo/nodos/sdk/go"
                output={`client := nodos.New(nodos.Config{
  Endpoint:  windowOrEnv("https://your-nodos-host"),
  IngestKey: "<YOUR_NODOS_INGEST_KEY>",
  ProjectID: "${detail.project.id}",
})
http.ListenAndServe(":8080", client.Middleware(router))`}
              />
              <TerminalPanel
                title="TypeScript / Express Middleware"
                subtitle="@nodos/sdk"
                output={`import { createNodosMiddleware } from './sdk/js'

app.use(createNodosMiddleware({
  endpoint: process.env.NODOS_ENDPOINT!,
  ingestKey: process.env.NODOS_INGEST_KEY!,
  projectId: "${detail.project.id}",
}))`}
              />
            </div>
          )}
        </div>
      )}

      {/* Create Project Modal */}
      {showCreate && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-xs">
          <div className="w-full max-w-lg rounded-[28px] border border-hairline bg-canvas p-7 shadow-card-float">
            <div className="flex items-center justify-between">
              <h3 className="text-xl font-semibold">Register Mandatory Project</h3>
              <button
                onClick={() => setShowCreate(false)}
                className="rounded-[10px] bg-surface-tile px-3 py-1 text-xs font-semibold text-ink-primary hover:bg-hairline"
              >
                Close
              </button>
            </div>

            {createdKey ? (
              <div className="mt-5 space-y-4">
                <div className="rounded-[16px] bg-emerald/15 p-4 text-xs text-[#1b7a46]">
                  Project registered! Copy this one-time SDK Ingest Key now:
                </div>
                <pre className="overflow-auto rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary">
                  NODOS_INGEST_KEY={createdKey}
                </pre>
              </div>
            ) : (
              <form onSubmit={handleCreate} className="mt-5 space-y-3.5">
                <input
                  required
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="Project Name (e.g. Billing Core API)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                <input
                  value={newRepo}
                  onChange={(e) => setNewRepo(e.target.value)}
                  placeholder="Git Repository (e.g. github.com/user/repo)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                <select
                  value={newNode}
                  onChange={(e) => setNewNode(e.target.value)}
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                >
                  <option value="">Select Target VPS Node (optional)</option>
                  {nodes.map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.name} ({n.hostname})
                    </option>
                  ))}
                </select>
                <input
                  value={newContainers}
                  onChange={(e) => setNewContainers(e.target.value)}
                  placeholder="Container names comma-separated (e.g. billing-api, billing-worker)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                {actionErr && (
                  <div className="rounded-[12px] border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                    {actionErr}
                  </div>
                )}
                <button
                  type="submit"
                  className="w-full rounded-[14px] bg-vermilion py-3 text-sm font-semibold text-white"
                >
                  Create & Issue SDK Key
                </button>
              </form>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
