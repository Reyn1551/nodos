import { useState } from 'react'
import { Play, Square, RotateCw, Trash2, FileText, Layers } from 'lucide-react'
import { ContainerRecord, VPSNode } from '../types'
import { apiFetch } from '../lib/api'
import { StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'
import { ConfirmModal } from '../components/ConfirmModal'

interface DockerPageProps {
  containers: ContainerRecord[]
  nodes: VPSNode[]
  onRefresh: () => void
}

export function DockerPage({ containers, nodes, onRefresh }: DockerPageProps) {
  const [nodeFilter, setNodeFilter] = useState('')
  const [tab, setTab] = useState<'containers' | 'compose'>('containers')
  const [logsOut, setLogsOut] = useState('')
  const [logsTitle, setLogsTitle] = useState('')
  const [removeTarget, setRemoveTarget] = useState<ContainerRecord | null>(null)
  const [actionErr, setActionErr] = useState('')

  // Compose studio
  const [composeNode, setComposeNode] = useState(nodes[0]?.id || '')
  const [composePath, setComposePath] = useState('/srv/apps/docker-compose.yml')
  const [composeYaml, setComposeYaml] = useState('')
  const [composeMsg, setComposeMsg] = useState('')

  const filtered = containers.filter((c) => (!nodeFilter ? true : c.node_id === nodeFilter))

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

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            Docker & Compose <span className="text-ink-display-muted">({containers.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Manage container lifecycles, inspect live streams, and redeploy Compose stacks across VPS nodes.
          </p>
        </div>

        <div className="flex items-center gap-2">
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

      {tab === 'containers' ? (
        <>
          <div className="flex flex-wrap items-center gap-3">
            <select
              value={nodeFilter}
              onChange={(e) => setNodeFilter(e.target.value)}
              className="rounded-[14px] bg-surface-tile px-4 py-2 text-xs font-medium"
            >
              <option value="">All VPS Nodes</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          </div>

          <div className="overflow-x-auto rounded-[24px] border border-hairline bg-canvas p-4 shadow-card-float">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-hairline text-ink-micro">
                <tr>
                  <th className="py-3 pl-2">Container</th>
                  <th className="py-3">Node</th>
                  <th className="py-3">Image</th>
                  <th className="py-3">State</th>
                  <th className="py-3">CPU / Mem</th>
                  <th className="py-3">Project Link</th>
                  <th className="py-3 pr-2 text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-hairline">
                {filtered.length === 0 ? (
                  <tr>
                    <td colSpan={7} className="py-8 text-center text-ink-secondary">
                      No containers reported yet. Ensure Docker is running on an enrolled VPS.
                    </td>
                  </tr>
                ) : (
                  filtered.map((c) => (
                    <tr key={c.id} className="hover:bg-surface-outer/60">
                      <td className="py-3 pl-2">
                        <div className="font-semibold text-ink-primary">{c.name}</div>
                        <div className="font-mono text-[11px] text-ink-micro">{c.ports || c.container_id}</div>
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
                        {c.project_id ? (
                          <span className="rounded-full bg-emerald/15 px-2.5 py-0.5 font-mono text-[11px] text-[#1b7a46]">
                            {c.project_id}
                          </span>
                        ) : (
                          <span className="rounded-full bg-amber px-2.5 py-0.5 text-[11px] font-semibold text-dark-base">
                            Unregistered
                          </span>
                        )}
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
                  ))
                )}
              </tbody>
            </table>
          </div>

          {logsTitle && <TerminalPanel title={`Container Logs: ${logsTitle}`} output={logsOut} />}
        </>
      ) : (
        <div className="rounded-[28px] border border-hairline bg-surface-outer p-6 space-y-4">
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
