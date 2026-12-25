import { useEffect, useRef, useState } from 'react'
import { FileText, FolderOpen, Link2, Play, RotateCw, Square, Trash2, Upload } from 'lucide-react'
import { ContainerRecord, Project, VPSNode } from '../types'
import { apiFetch } from '../lib/api'
import { hrefFor, navigate } from '../lib/route'
import { StatusBadge } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'
import { TerminalPanel } from '../components/TerminalPanel'
import { btnIcon, btnPrimary, btnSecondary, cardCls, Field, inputCls, Modal, Notice, PageHeader, Segmented, Spinner, Tone } from '../components/ui'

interface DockerPageProps {
  containers: ContainerRecord[]
  nodes: VPSNode[]
  projects: Project[]
  /** A container to show first. */
  focusId: string
  tab: string
  onRefresh: () => Promise<void>
}

type Action = 'start' | 'stop' | 'restart' | 'remove'

/** Things about a container that deserve a look, in words. */
export function containerWarnings(c: ContainerRecord): string[] {
  const s = c.security
  return [
    s?.privileged && 'runs privileged',
    s?.docker_sock && 'can control Docker',
    s?.public_ports?.length && `open to the internet on ${s.public_ports.join(', ')}`,
    s?.oom_killed && 'was killed for using too much memory',
    c.restarts >= 5 && `restarted ${c.restarts} times`,
  ].filter((x): x is string => !!x)
}

const isRunning = (c: ContainerRecord) => c.state.toLowerCase() === 'running'

export function DockerPage({ containers, nodes, projects, focusId, tab: rawTab, onRefresh }: DockerPageProps) {
  const tab = rawTab === 'compose' ? 'compose' : 'containers'
  const [node, setNode] = useState('')
  const [project, setProject] = useState('')
  const [show, setShow] = useState<'all' | 'stopped' | 'warnings'>('all')
  const [query, setQuery] = useState('')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [linking, setLinking] = useState(false)
  const [busy, setBusy] = useState('')
  const [confirm, setConfirm] = useState<{ c: ContainerRecord; action: 'stop' | 'remove' } | null>(null)
  const [logsOf, setLogsOf] = useState<ContainerRecord | null>(null)
  const focused = useRef<HTMLLIElement>(null)

  useEffect(() => {
    if (focusId) focused.current?.scrollIntoView({ block: 'center' })
  }, [focusId])

  const names = new Map(projects.map((p) => [p.id, p.name]))
  const groupOf = (c: ContainerRecord) => (c.project_id && names.has(c.project_id) ? c.project_id : '')
  const q = query.toLowerCase()
  const shown = containers.filter(
    (c) =>
      (!node || c.node_id === node) &&
      (!project || (project === 'none' ? groupOf(c) === '' : c.project_id === project)) &&
      (show === 'all' || (show === 'stopped' ? !isRunning(c) : containerWarnings(c).length > 0)) &&
      (!q || `${c.name} ${c.image} ${c.ports}`.toLowerCase().includes(q))
  )
  const groups = new Map<string, ContainerRecord[]>()
  for (const c of shown) groups.set(groupOf(c), [...(groups.get(groupOf(c)) || []), c])
  const sorted = [...groups].sort(([a], [b]) => (a === '' ? 1 : b === '' ? -1 : names.get(a)!.localeCompare(names.get(b)!)))

  const act = async (c: ContainerRecord, action: Action) => {
    setBusy(c.id)
    setMsg(null)
    try {
      await apiFetch(`/api/v1/docker/${c.node_id}/containers/${c.container_id}/action`, { method: 'POST', body: JSON.stringify({ action }) })
      await onRefresh()
      setMsg({ tone: 'ok', text: `${c.name}: ${{ start: 'started', stop: 'stopped', restart: 'restarted', remove: 'removed' }[action]}.` })
    } finally {
      setBusy('')
    }
  }
  const actOrReport = (c: ContainerRecord, action: Action) => act(c, action).catch((err) => setMsg({ tone: 'error', text: `${c.name}: ${err.message}` }))

  const assign = async (c: ContainerRecord, projectId: string) => {
    setBusy(c.id)
    setMsg(null)
    try {
      await apiFetch(`/api/v1/docker/containers/${c.id}/project`, { method: 'PATCH', body: JSON.stringify({ project_id: projectId }) })
      await onRefresh()
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    } finally {
      setBusy('')
    }
  }

  const matchAll = async () => {
    setLinking(true)
    setMsg(null)
    let linked = 0
    const failed: string[] = []
    for (const p of projects.filter((p) => p.project_type !== 'static')) {
      try {
        linked += (await apiFetch<{ linked_count: number }>(`/api/v1/projects/${p.id}/auto-link-docker`, { method: 'POST' })).linked_count || 0
      } catch {
        failed.push(p.name)
      }
    }
    await onRefresh()
    setMsg(failed.length ? { tone: 'warn', text: `${linked} matched. Could not check ${failed.join(', ')}.` } : { tone: 'ok', text: `${linked} new ${linked === 1 ? 'container' : 'containers'} matched to projects.` })
    setLinking(false)
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Docker"
        count={containers.length}
        actions={
          <button onClick={matchAll} disabled={linking || projects.length === 0} className={btnSecondary}>
            {linking ? <Spinner /> : <Link2 className="h-4 w-4" aria-hidden="true" />} Match to projects
          </button>
        }
      >
        Containers per project, their logs, and Compose files on your servers.
      </PageHeader>
      <Segmented
        label="Docker view"
        value={tab}
        onChange={(t) => navigate('docker', '', t === 'compose' ? 'compose' : '')}
        options={[
          { value: 'containers', label: 'Containers' },
          { value: 'compose', label: 'Compose files' },
        ]}
      />
      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          {msg.text}
        </Notice>
      )}

      {tab === 'compose' ? (
        <Compose nodes={nodes} onApplied={onRefresh} />
      ) : (
        <>
          <div className="flex flex-wrap items-end gap-3">
            <Segmented
              label="Show"
              value={show}
              onChange={setShow}
              options={[
                { value: 'all', label: `All (${containers.length})` },
                { value: 'stopped', label: `Not running (${containers.filter((c) => !isRunning(c)).length})` },
                { value: 'warnings', label: `Needs a look (${containers.filter((c) => containerWarnings(c).length > 0).length})` },
              ]}
            />
            <div className="min-w-0 flex-1 basis-36 sm:max-w-44">
              <Field label="Server">
                {(id) => (
                  <select id={id} value={node} onChange={(e) => setNode(e.target.value)} className={inputCls}>
                    <option value="">All servers</option>
                    {nodes.map((n) => (
                      <option key={n.id} value={n.id}>
                        {n.name}
                      </option>
                    ))}
                  </select>
                )}
              </Field>
            </div>
            <div className="min-w-0 flex-1 basis-36 sm:max-w-52">
              <Field label="Project">
                {(id) => (
                  <select id={id} value={project} onChange={(e) => setProject(e.target.value)} className={inputCls}>
                    <option value="">All projects</option>
                    {projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                    <option value="none">No project</option>
                  </select>
                )}
              </Field>
            </div>
            <div className="min-w-0 flex-1 basis-40 sm:max-w-64">
              <Field label="Find">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Name, image or port" className={inputCls} />}</Field>
            </div>
          </div>

          {shown.length === 0 && (
            <div className={`${cardCls} text-sm text-ink-secondary`}>{containers.length === 0 ? 'No container was reported. Docker has to run on a server that is connected to Nodos.' : 'No container matches these filters.'}</div>
          )}

          {sorted.map(([pid, list]) => (
            <section key={pid} className={cardCls} aria-label={names.get(pid) || 'No project'}>
              <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
                {pid ? (
                  <a href={hrefFor('projects', pid, 'resources')} className="inline-flex min-h-11 items-center hover:underline">
                    {names.get(pid)}
                  </a>
                ) : (
                  'No project'
                )}
                <span className="text-sm font-normal text-ink-secondary">
                  {list.filter(isRunning).length} of {list.length} running
                </span>
              </h2>
              <ul className="mt-1 divide-y divide-hairline">
                {list.map((c) => {
                  const warnings = containerWarnings(c)
                  const working = busy === c.id
                  return (
                    <li key={c.id} ref={c.id === focusId ? focused : undefined} className={`flex flex-wrap items-center gap-x-4 gap-y-2.5 py-3 ${c.id === focusId ? 'rounded-[14px] bg-surface-outer px-3' : ''}`}>
                      <div className="min-w-0 flex-1 basis-64">
                        <p className="flex flex-wrap items-center gap-2">
                          <span className="min-w-0 break-all text-sm font-semibold">{c.name}</span> <StatusBadge status={c.state} />
                        </p>
                        <p className="break-all font-mono text-xs text-ink-secondary">{c.image}</p>
                        <p className="break-words text-xs text-ink-secondary">{[c.node_name || c.node_id, c.status, c.ports].filter(Boolean).join(', ')}</p>
                        {warnings.length > 0 && <p className="mt-0.5 break-words text-xs font-semibold text-warn-ink">{warnings.join(', ')}</p>}
                      </div>
                      <p className="font-mono text-xs">
                        CPU {c.cpu_pct.toFixed(1)}%
                        <span className="block">
                          {c.mem_used_mb.toFixed(0)}
                          {c.mem_limit_mb > 0 ? ` of ${c.mem_limit_mb.toFixed(0)}` : ''} MB
                        </span>
                      </p>
                      <div className="w-full sm:w-44">
                        <select aria-label={`Project of ${c.name}`} value={groupOf(c)} disabled={working} onChange={(e) => void assign(c, e.target.value)} className={inputCls}>
                          <option value="">No project</option>
                          {projects.map((p) => (
                            <option key={p.id} value={p.id}>
                              {p.name}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div className="flex gap-1.5">
                        <button onClick={() => setLogsOf(c)} title="Logs" aria-label={`Logs of ${c.name}`} className={btnIcon}>
                          <FileText className="h-4 w-4" aria-hidden="true" />
                        </button>
                        <button onClick={() => void actOrReport(c, isRunning(c) ? 'restart' : 'start')} disabled={working} title={isRunning(c) ? 'Restart' : 'Start'} aria-label={`${isRunning(c) ? 'Restart' : 'Start'} ${c.name}`} className={btnIcon}>
                          {working ? <Spinner /> : isRunning(c) ? <RotateCw className="h-4 w-4" aria-hidden="true" /> : <Play className="h-4 w-4" aria-hidden="true" />}
                        </button>
                        {isRunning(c) && (
                          <button onClick={() => setConfirm({ c, action: 'stop' })} disabled={working} title="Stop" aria-label={`Stop ${c.name}`} className={btnIcon}>
                            <Square className="h-4 w-4" aria-hidden="true" />
                          </button>
                        )}
                        <button onClick={() => setConfirm({ c, action: 'remove' })} disabled={working} title="Remove" aria-label={`Remove ${c.name}`} className={`${btnIcon} text-danger`}>
                          <Trash2 className="h-4 w-4" aria-hidden="true" />
                        </button>
                      </div>
                    </li>
                  )
                })}
              </ul>
            </section>
          ))}
        </>
      )}

      {logsOf && <Logs container={logsOf} onClose={() => setLogsOf(null)} />}
      <ConfirmModal
        open={!!confirm}
        title={confirm?.action === 'remove' ? `Remove ${confirm.c.name}` : `Stop ${confirm?.c.name}?`}
        description={
          confirm?.action === 'remove'
            ? `The container is deleted from ${confirm.c.node_name || confirm.c.node_id}, running or not. Data outside its volumes is lost.`
            : `What it serves on ${confirm?.c.node_name || confirm?.c.node_id} goes offline until you start it again.`
        }
        confirmWord={confirm?.action === 'remove' ? confirm.c.name : undefined}
        confirmLabel={confirm?.action === 'remove' ? 'Remove container' : 'Stop container'}
        onCancel={() => setConfirm(null)}
        onConfirm={async () => {
          await act(confirm!.c, confirm!.action)
          setConfirm(null)
        }}
      />
    </div>
  )
}

function Logs({ container: c, onClose }: { container: ContainerRecord; onClose: () => void }) {
  const [out, setOut] = useState('')
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [tail, setTail] = useState<'150' | '500' | '1000'>('150')
  const [round, setRound] = useState(0)

  useEffect(() => {
    let active = true
    setBusy(true)
    setError('')
    apiFetch<{ stdout: string; error?: string }>(`/api/v1/docker/${c.node_id}/containers/${c.container_id}/logs?tail=${tail}`)
      .then((res) => {
        if (!active) return
        if (res.error && !res.stdout) setError(res.error)
        setOut(res.stdout || '')
      })
      .catch((err) => active && setError(err.message))
      .finally(() => active && setBusy(false))
    return () => {
      active = false
    }
  }, [c.node_id, c.container_id, tail, round])

  return (
    <Modal wide title={`Logs of ${c.name}`} description={c.node_name || c.node_id} onClose={onClose}>
      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Segmented
            label="Lines"
            value={tail}
            onChange={setTail}
            options={[
              { value: '150', label: '150 lines' },
              { value: '500', label: '500' },
              { value: '1000', label: '1000' },
            ]}
          />
          <button onClick={() => setRound((n) => n + 1)} disabled={busy} className={btnSecondary}>
            {busy ? <Spinner /> : <RotateCw className="h-4 w-4" aria-hidden="true" />} Reload
          </button>
        </div>
        {error && <Notice tone="error">{error}</Notice>}
        <TerminalPanel title={c.name} output={out} loading={busy} />
      </div>
    </Modal>
  )
}

function Compose({ nodes, onApplied }: { nodes: VPSNode[]; onApplied: () => Promise<void> }) {
  const [node, setNode] = useState(nodes[0]?.id || '')
  const [path, setPath] = useState('/opt/app/docker-compose.yml')
  const [yaml, setYaml] = useState('')
  const [busy, setBusy] = useState<'' | 'load' | 'save' | 'apply'>('')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [confirm, setConfirm] = useState(false)

  const load = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy('load')
    setMsg(null)
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(`/api/v1/docker/${node}/compose?path=${encodeURIComponent(path)}`)
      if (res.error) setMsg({ tone: 'error', text: res.error })
      else setYaml(res.stdout || '')
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    } finally {
      setBusy('')
    }
  }

  const save = async (apply: boolean) => {
    setBusy(apply ? 'apply' : 'save')
    setMsg(null)
    try {
      const res = await apiFetch<{ stdout: string; error?: string }>(`/api/v1/docker/${node}/compose`, { method: 'PUT', body: JSON.stringify({ path, content: yaml, apply }) })
      setMsg(res.error ? { tone: 'error', text: res.error } : { tone: 'ok', text: res.stdout?.trim() || 'Saved.' })
      if (apply) await onApplied()
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    } finally {
      setBusy('')
    }
  }

  return (
    <section className={`${cardCls} space-y-4`} aria-label="Compose files">
      <form onSubmit={load} className="flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1 basis-40 sm:max-w-52">
          <Field label="Server">
            {(id) => (
              <select id={id} required value={node} onChange={(e) => setNode(e.target.value)} className={inputCls}>
                <option value="">Choose a server</option>
                {nodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
        </div>
        <div className="min-w-0 flex-[2] basis-60">
          <Field label="File on the server">{(id) => <input id={id} required value={path} onChange={(e) => setPath(e.target.value)} className={`${inputCls} font-mono`} />}</Field>
        </div>
        <button type="submit" disabled={busy !== '' || !node} className={btnSecondary}>
          {busy === 'load' ? <Spinner /> : <FolderOpen className="h-4 w-4" aria-hidden="true" />} Open
        </button>
      </form>
      <Field label="Contents">
        {(id) => (
          <textarea
            id={id}
            rows={18}
            spellCheck={false}
            value={yaml}
            onChange={(e) => setYaml(e.target.value)}
            placeholder="Open a file, or paste one here."
            className="w-full rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs text-ink-primary"
          />
        )}
      </Field>
      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          <span className="whitespace-pre-wrap">{msg.text}</span>
        </Notice>
      )}
      <div className="flex flex-wrap gap-2">
        <button onClick={() => setConfirm(true)} disabled={busy !== '' || !node || !yaml.trim()} className={btnPrimary}>
          {busy === 'apply' ? <Spinner /> : <Upload className="h-4 w-4" aria-hidden="true" />} Save and start
        </button>
        <button onClick={() => void save(false)} disabled={busy !== '' || !node || !yaml.trim()} className={btnSecondary}>
          {busy === 'save' && <Spinner />} Save only
        </button>
      </div>
      <ConfirmModal
        open={confirm}
        title="Save and start this file?"
        description={`${path} on ${nodes.find((n) => n.id === node)?.name || node} is overwritten and "docker compose up" runs. Changed containers restart.`}
        confirmLabel="Save and start"
        onCancel={() => setConfirm(false)}
        onConfirm={() => {
          setConfirm(false)
          void save(true)
        }}
      />
    </section>
  )
}
