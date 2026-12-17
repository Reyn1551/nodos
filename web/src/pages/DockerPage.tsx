import { useState } from 'react'
import { Play, Square, RotateCw, Trash2, FileText, Layers, Link2, FolderGit2, Box } from 'lucide-react'
import { ContainerRecord, Project, VPSNode } from '../types'
import { apiFetch } from '../lib/api'
import { StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'
import { ConfirmModal } from '../components/ConfirmModal'

interface DockerPageProps {
  containers: ContainerRecord[]
  nodes: VPSNode[]
  projects: Project[]
  onRefresh: () => void
}

export function DockerPage({ containers, nodes, projects, onRefresh }: DockerPageProps) {
  const [nodeFilter, setNodeFilter] = useState('')
  const [projectFilter, setProjectFilter] = useState<string>('all')
  const [tab, setTab] = useState<'containers' | 'compose'>('containers')
  const [logsOut, setLogsOut] = useState('')
  const [logsTitle, setLogsTitle] = useState('')
  const [removeTarget, setRemoveTarget] = useState<ContainerRecord | null>(null)
  const [actionErr, setActionErr] = useState('')
  const [linkMsg, setLinkMsg] = useState('')
  const [linkingId, setLinkingId] = useState('')
  const [assigningId, setAssigningId] = useState('')

  // Compose studio
  const [composeNode, setComposeNode] = useState(nodes[0]?.id || '')
  const [composePath, setComposePath] = useState('/srv/apps/docker-compose.yml')
  const [composeYaml, setComposeYaml] = useState('')
  const [composeMsg, setComposeMsg] = useState('')

  const filteredByNode = containers.filter((c) => (!nodeFilter ? true : c.node_id === nodeFilter))

  const runAction = async (c: ContainerRecord, action: 'start' | 'stop' | 'restart' | 'remove') => {
    setActionErr('')
    try {
      await apiFetch(`/api/v1/docker/${c.node_id}/containers/${c.container_id}/action`, {
        method: 'POST',
        body: JSON.stringify({ action }),
      })
      onRefresh()
    } catch (err: any) {
      setActionErr(err.message)
    }
  }

  const loadLogs = async (c: ContainerRecord) => {
    setActionErr('')
    setLogsTitle(`${c.name} (${c.node_name || c.node_id})`)
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(
        `/api/v1/docker/${c.node_id}/containers/${c.container_id}/logs?tail=150`
      )
      setLogsOut(res.stdout || res.error || 'No log lines returned.')
    } catch (err: any) {
      setLogsOut(`Error fetching logs: ${err.message}`)
    }
  }

  const autoLinkProject = async (pid: string, label: string) => {
    setActionErr('')
    setLinkMsg('')
    setLinkingId(pid)
    try {
      const res = await apiFetch<{ linked_count: number; total_count: number }>(
        `/api/v1/projects/${pid}/auto-link-docker`,
        { method: 'POST' }
      )
      setLinkMsg(`${label}: auto-linked ${res.linked_count} container(s) (${res.total_count} connected).`)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || `Failed to auto-link ${label}`)
    } finally {
      setLinkingId('')
    }
  }

  const autoLinkAllProjects = async () => {
    const vpsProjects = projects.filter((p) => p.project_type !== 'static')
    const targets = vpsProjects.length > 0 ? vpsProjects : projects
    if (targets.length === 0) {
      setActionErr('Register at least one project first so Nodos can match Docker containers.')
      return
    }
    setActionErr('')
    setLinkMsg('')
    setLinkingId('all')
    let totalLinked = 0
    try {
      for (const p of targets) {
        const res = await apiFetch<{ linked_count: number }>(
          `/api/v1/projects/${p.id}/auto-link-docker`,
          { method: 'POST' }
        )
        totalLinked += res.linked_count || 0
      }
      setLinkMsg(`Scanned ${targets.length} project(s): auto-linked ${totalLinked} new container(s).`)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to auto-link containers across projects')
    } finally {
      setLinkingId('')
    }
  }

  const assignContainerProject = async (c: ContainerRecord, targetProjectId: string) => {
    setActionErr('')
    setAssigningId(c.id)
    try {
      await apiFetch(`/api/v1/docker/containers/${c.id}/project`, {
        method: 'PATCH',
        body: JSON.stringify({ project_id: targetProjectId }),
      })
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to update container project link')
    } finally {
      setAssigningId('')
    }
  }

  const loadCompose = async () => {
    if (!composeNode) return
    setComposeMsg('')
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(
        `/api/v1/docker/${composeNode}/compose?path=${encodeURIComponent(composePath)}`
      )
      setComposeYaml(res.stdout || '')
      if (res.error) setComposeMsg(res.error)
    } catch (err: any) {
      setComposeMsg(err.message)
    }
  }

  const applyCompose = async (deploy: boolean) => {
    if (!composeNode) return
    setComposeMsg('')
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(
        `/api/v1/docker/${composeNode}/compose`,
        {
          method: 'PUT',
          body: JSON.stringify({ path: composePath, content: composeYaml, apply: deploy }),
        }
      )
      setComposeMsg(res.stdout || res.error || 'Saved.')
      onRefresh()
    } catch (err: any) {
      setComposeMsg(err.message)
    }
  }

  const projectMap = new Map(projects.map((p) => [p.id, p]))
  const grouped = new Map<string, ContainerRecord[]>()
  for (const c of filteredByNode) {
    const key = c.project_id && projectMap.has(c.project_id) ? c.project_id : 'unassigned'
    if (projectFilter !== 'all' && key !== projectFilter) continue
    const list = grouped.get(key) || []
    list.push(c)
    grouped.set(key, list)
  }
  if (projectFilter === 'all') {
    for (const p of projects) {
      if ((p.project_type !== 'static' || grouped.has(p.id)) && !grouped.has(p.id)) {
        grouped.set(p.id, [])
      }
    }
  } else if (projectFilter !== 'unassigned' && !grouped.has(projectFilter)) {
    grouped.set(projectFilter, [])
  }

  const unassignedCount = filteredByNode.filter((c) => !c.project_id || !projectMap.has(c.project_id)).length

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-medium tracking-tight text-ink-primary sm:text-3xl">
            Docker & Compose <span className="text-ink-display-muted">({containers.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Auto-linked containers organized by project, live logs, and remote Compose deployments.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {tab === 'containers' && (
            <button
              onClick={autoLinkAllProjects}
              disabled={linkingId !== ''}
              className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110 disabled:opacity-50"
            >
              <Link2 className={`h-3.5 w-3.5 ${linkingId === 'all' ? 'animate-spin' : ''}`} />
              {linkingId === 'all' ? 'Linking...' : 'Auto-Link All Projects'}
            </button>
          )}
          <div className="flex rounded-full bg-surface-tile p-1 text-xs font-medium">
            <button
              onClick={() => setTab('containers')}
              className={`rounded-full px-4 py-1.5 ${
                tab === 'containers'
                  ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                  : 'text-ink-secondary'
              }`}
            >
              Containers
            </button>
            <button
              onClick={() => setTab('compose')}
              className={`rounded-full px-4 py-1.5 ${
                tab === 'compose'
                  ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                  : 'text-ink-secondary'
              }`}
            >
              Compose Studio
            </button>
          </div>
        </div>
      </div>

      {actionErr && (
        <div className="rounded-[16px] bg-vermilion/10 px-4 py-3 text-xs font-medium text-vermilion">
          {actionErr}
        </div>
      )}
      {linkMsg && (
        <div className="rounded-[16px] bg-emerald/15 px-4 py-3 text-xs font-medium text-[#1b7a46]">
          {linkMsg}
        </div>
      )}

      {tab === 'containers' ? (
        <>
          <div className="flex flex-wrap items-center gap-3">
            <select
              value={nodeFilter}
              onChange={(e) => setNodeFilter(e.target.value)}
              className="rounded-[14px] bg-surface-tile px-4 py-2 text-xs font-medium text-ink-primary"
            >
              <option value="">All VPS Nodes</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>

            <div className="no-scrollbar flex max-w-full flex-1 items-center gap-1.5 overflow-x-auto rounded-full bg-surface-tile p-1 text-xs font-medium">
              <button
                onClick={() => setProjectFilter('all')}
                className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                  projectFilter === 'all' ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
                }`}
              >
                All Projects ({filteredByNode.length})
              </button>
              {projects.map((p) => {
                const cnt = filteredByNode.filter((c) => c.project_id === p.id).length
                return (
                  <button
                    key={p.id}
                    onClick={() => setProjectFilter(p.id)}
                    className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                      projectFilter === p.id
                        ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                        : 'text-ink-secondary'
                    }`}
                  >
                    {p.name} ({cnt})
                  </button>
                )
              })}
              {unassignedCount > 0 && (
                <button
                  onClick={() => setProjectFilter('unassigned')}
                  className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                    projectFilter === 'unassigned'
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary'
                  }`}
                >
                  Unassigned ({unassignedCount})
                </button>
              )}
            </div>
          </div>

          <div className="space-y-4">
            {Array.from(grouped.entries()).length === 0 ? (
              <div className="rounded-[24px] border border-hairline bg-canvas p-8 text-center text-xs text-ink-secondary shadow-card-float">
                No containers reported yet. Ensure Docker is running on an enrolled VPS.
              </div>
            ) : (
              Array.from(grouped.entries()).map(([key, list]) => {
                const proj = key !== 'unassigned' ? projectMap.get(key) : undefined
                const runningCnt = list.filter((c) => c.state.toLowerCase() === 'running').length
                return (
                  <div
                    key={key}
                    className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 shadow-card-float sm:p-5"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        {proj ? (
                          <FolderGit2 className="h-4 w-4 shrink-0 text-vermilion" />
                        ) : (
                          <Box className="h-4 w-4 shrink-0 text-ink-secondary" />
                        )}
                        <h2 className="truncate text-base font-semibold text-ink-primary">
                          {proj ? proj.name : 'Unassigned Containers'}
                        </h2>
                        {proj && (
                          <span className="rounded-full bg-surface-tile px-2.5 py-0.5 text-[11px] font-medium text-ink-secondary">
                            {proj.environment}
                          </span>
                        )}
                        <span className="rounded-full bg-surface-outer px-2.5 py-0.5 font-mono text-[11px] text-ink-secondary">
                          {runningCnt}/{list.length} running
                        </span>
                      </div>
                      {proj && (
                        <button
                          onClick={() => autoLinkProject(proj.id, proj.name)}
                          disabled={linkingId !== ''}
                          className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-surface-outer px-3 py-1.5 text-xs font-medium text-ink-primary hover:bg-surface-tile disabled:opacity-50"
                        >
                          <Link2 className={`h-3.5 w-3.5 text-vermilion ${linkingId === proj.id ? 'animate-spin' : ''}`} />
                          {linkingId === proj.id ? 'Linking...' : 'Auto-Link'}
                        </button>
                      )}
                    </div>

                    {list.length === 0 ? (
                      <p className="mt-3 text-xs text-ink-secondary">
                        No containers linked to this project yet. Click Auto-Link above or select this project from an Unassigned container dropdown.
                      </p>
                    ) : (
                      <>
                        {/* Mobile cards */}
                        <div className="mt-3 space-y-2.5 md:hidden">
                          {list.map((c) => (
                            <div key={c.id} className="space-y-2.5 rounded-[16px] bg-surface-outer p-3.5 text-xs">
                              <div className="flex items-start justify-between gap-2">
                                <div className="min-w-0">
                                  <div className="truncate font-semibold text-ink-primary">{c.name}</div>
                                  <div className="truncate font-mono text-[11px] text-ink-micro">
                                    {c.node_name || c.node_id} · {c.ports || c.container_id}
                                  </div>
                                </div>
                                <StatusBadge status={c.state} />
                              </div>
                              <div className="truncate font-mono text-[11px] text-ink-secondary">{c.image}</div>
                              <div className="flex flex-wrap items-center justify-between gap-2">
                                <span className="font-mono text-[11px] text-ink-primary">
                                  {c.cpu_pct.toFixed(1)}% · {c.mem_used_mb.toFixed(0)} MB
                                </span>
                                <select
                                  value={c.project_id || ''}
                                  disabled={assigningId === c.id}
                                  onChange={(e) => assignContainerProject(c, e.target.value)}
                                  className="rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 text-[11px] font-medium text-ink-primary"
                                >
                                  <option value="">Unassigned</option>
                                  {projects.map((p) => (
                                    <option key={p.id} value={p.id}>
                                      {p.name}
                                    </option>
                                  ))}
                                </select>
                              </div>
                              <div className="flex items-center justify-end gap-1.5 pt-1">
                                <button
                                  onClick={() => runAction(c, 'start')}
                                  title="Start"
                                  className="rounded-[10px] bg-canvas p-1.5 hover:bg-emerald hover:text-white"
                                >
                                  <Play className="h-3.5 w-3.5" />
                                </button>
                                <button
                                  onClick={() => runAction(c, 'stop')}
                                  title="Stop"
                                  className="rounded-[10px] bg-canvas p-1.5 hover:bg-hairline"
                                >
                                  <Square className="h-3.5 w-3.5" />
                                </button>
                                <button
                                  onClick={() => runAction(c, 'restart')}
                                  title="Restart"
                                  className="rounded-[10px] bg-canvas p-1.5 hover:bg-amber"
                                >
                                  <RotateCw className="h-3.5 w-3.5" />
                                </button>
                                <button
                                  onClick={() => loadLogs(c)}
                                  title="Logs"
                                  className="rounded-[10px] bg-canvas p-1.5 hover:bg-hairline"
                                >
                                  <FileText className="h-3.5 w-3.5" />
                                </button>
                                <button
                                  onClick={() => setRemoveTarget(c)}
                                  title="Remove"
                                  className="rounded-[10px] bg-canvas p-1.5 hover:bg-vermilion hover:text-white"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              </div>
                            </div>
                          ))}
                        </div>

                        {/* Desktop table */}
                        <div className="mt-3 hidden overflow-x-auto md:block">
                          <table className="w-full text-left text-xs">
                            <thead className="border-b border-hairline text-ink-micro">
                              <tr>
                                <th className="py-2.5 pl-2">Container</th>
                                <th className="py-2.5">Node</th>
                                <th className="py-2.5">Image</th>
                                <th className="py-2.5">State</th>
                                <th className="py-2.5">CPU / Mem</th>
                                <th className="py-2.5">Project Link</th>
                                <th className="py-2.5 pr-2 text-right">Actions</th>
                              </tr>
                            </thead>
                            <tbody className="divide-y divide-hairline">
                              {list.map((c) => (
                                <tr key={c.id} className="hover:bg-surface-outer/60">
                                  <td className="py-3 pl-2">
                                    <div className="font-semibold text-ink-primary">{c.name}</div>
                                    <div className="font-mono text-[11px] text-ink-micro">
                                      {c.ports || c.container_id}
                                    </div>
                                  </td>
                                  <td className="py-3 font-mono text-ink-secondary">{c.node_name || c.node_id}</td>
                                  <td className="max-w-[180px] truncate py-3 font-mono text-ink-secondary">
                                    {c.image}
                                  </td>
                                  <td className="py-3">
                                    <StatusBadge status={c.state} />
                                  </td>
                                  <td className="py-3 font-mono">
                                    {c.cpu_pct.toFixed(1)}% · {c.mem_used_mb.toFixed(0)} MB
                                  </td>
                                  <td className="py-3">
                                    <select
                                      value={c.project_id || ''}
                                      disabled={assigningId === c.id}
                                      onChange={(e) => assignContainerProject(c, e.target.value)}
                                      className={`rounded-full px-2.5 py-1 text-[11px] font-medium ${
                                        c.project_id && projectMap.has(c.project_id)
                                          ? 'bg-emerald/15 text-[#1b7a46]'
                                          : 'bg-surface-tile text-ink-primary'
                                      }`}
                                    >
                                      <option value="">Unassigned</option>
                                      {projects.map((p) => (
                                        <option key={p.id} value={p.id}>
                                          {p.name}
                                        </option>
                                      ))}
                                    </select>
                                  </td>
                                  <td className="py-3 pr-2">
                                    <div className="flex items-center justify-end gap-1">
                                      <button
                                        onClick={() => runAction(c, 'start')}
                                        title="Start"
                                        className="rounded-[10px] bg-surface-tile p-1.5 hover:bg-emerald hover:text-white"
                                      >
                                        <Play className="h-3.5 w-3.5" />
                                      </button>
                                      <button
                                        onClick={() => runAction(c, 'stop')}
                                        title="Stop"
                                        className="rounded-[10px] bg-surface-tile p-1.5 hover:bg-hairline"
                                      >
                                        <Square className="h-3.5 w-3.5" />
                                      </button>
                                      <button
                                        onClick={() => runAction(c, 'restart')}
                                        title="Restart"
                                        className="rounded-[10px] bg-surface-tile p-1.5 hover:bg-amber"
                                      >
                                        <RotateCw className="h-3.5 w-3.5" />
                                      </button>
                                      <button
                                        onClick={() => loadLogs(c)}
                                        title="Logs"
                                        className="rounded-[10px] bg-surface-tile p-1.5 hover:bg-hairline"
                                      >
                                        <FileText className="h-3.5 w-3.5" />
                                      </button>
                                      <button
                                        onClick={() => setRemoveTarget(c)}
                                        title="Remove"
                                        className="rounded-[10px] bg-surface-tile p-1.5 hover:bg-vermilion hover:text-white"
                                      >
                                        <Trash2 className="h-3.5 w-3.5" />
                                      </button>
                                    </div>
                                  </td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        </div>
                      </>
                    )}
                  </div>
                )
              })
            )}
          </div>

          {logsTitle && <TerminalPanel title={`Container Logs: ${logsTitle}`} output={logsOut} />}
        </>
      ) : (
        <div className="space-y-4 rounded-[28px] border border-hairline bg-surface-outer p-6">
          <div className="flex flex-wrap items-center gap-3">
            <Layers className="h-4 w-4 text-vermilion" />
            <select
              value={composeNode}
              onChange={(e) => setComposeNode(e.target.value)}
              className="rounded-[14px] bg-canvas px-4 py-2 text-xs font-medium"
            >
              <option value="">Select VPS Node</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
            <input
              value={composePath}
              onChange={(e) => setComposePath(e.target.value)}
              className="flex-1 rounded-[14px] bg-canvas px-4 py-2 font-mono text-xs"
            />
            <button
              onClick={loadCompose}
              className="rounded-[14px] border border-hairline bg-canvas px-4 py-2 text-xs font-semibold text-ink-primary hover:bg-surface-tile"
            >
              Load File
            </button>
            <button
              onClick={() => applyCompose(true)}
              className="rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
            >
              Save & Compose Up
            </button>
          </div>
          <textarea
            value={composeYaml}
            onChange={(e) => setComposeYaml(e.target.value)}
            rows={14}
            placeholder="Load a docker-compose.yml file from a connected VPS or paste stack YAML here..."
            className="w-full rounded-[20px] border border-hairline bg-canvas p-5 font-mono text-xs text-ink-primary focus:outline-2 focus:outline-vermilion"
          />
          {composeMsg && (
            <div className="rounded-[14px] bg-canvas p-3 font-mono text-xs text-ink-primary">
              {composeMsg}
            </div>
          )}
        </div>
      )}

      <ConfirmModal
        open={!!removeTarget}
        title="Remove Container"
        description={`Force remove container "${removeTarget?.name}" from ${removeTarget?.node_name || removeTarget?.node_id}?`}
        confirmWord={removeTarget?.name}
        confirmLabel="Remove Container"
        onCancel={() => setRemoveTarget(null)}
        onConfirm={async () => {
          if (removeTarget) await runAction(removeTarget, 'remove')
          setRemoveTarget(null)
        }}
      />
    </div>
  )
}
