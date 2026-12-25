import { useCallback, useEffect, useRef, useState } from 'react'
import { ExternalLink, FolderGit2, Plus } from 'lucide-react'
import { APIEndpoint, APIMetricAggregate, AuditScorePoint, ContainerRecord, DatabaseRecord, Deployment, ErrorGroup, Project, ProjectAuditReport, VPSNode } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { hrefFor, navigate } from '../lib/route'
import { StatusBadge } from '../components/Charts'
import { AuditPanel, scoreTone } from '../components/projects/AuditPanel'
import { DeployPanel } from '../components/projects/DeployPanel'
import { CreateProjectModal } from '../components/projects/ProjectForm'
import { ResourcesPanel } from '../components/projects/ResourcesPanel'
import { SecretsPanel } from '../components/projects/SecretsPanel'
import { SettingsPanel } from '../components/projects/SettingsPanel'
import { btnPrimary, btnSecondary, cardCls, CodeBlock, Field, inputCls, Notice, PageHeader, pillCls, Segmented, Spinner } from '../components/ui'

interface ProjectsPageProps {
  projects: Project[]
  nodes: VPSNode[]
  selected: string
  tab: string
  canManage: boolean
  onRefresh: () => Promise<void>
}

interface ProjectDetail {
  project: Project
  deployments: Deployment[] | null
  api_metrics?: APIMetricAggregate[] | null
  errors?: ErrorGroup[] | null
  containers?: ContainerRecord[] | null
  endpoints?: APIEndpoint[] | null
  databases?: DatabaseRecord[] | null
  audit?: ProjectAuditReport | null
  audit_trend?: AuditScorePoint[] | null
}

const TABS = [
  { value: 'health', label: 'Audit' },
  { value: 'resources', label: 'Resources' },
  { value: 'deploy', label: 'Deploy' },
  { value: 'secrets', label: 'Secrets' },
  { value: 'sdk', label: 'SDK' },
  { value: 'settings', label: 'Settings' },
] as const
type Tab = (typeof TABS)[number]['value']

const trouble = (p: Project) => (p.compliance_status === 'Connected' ? 0 : 100) + (p.last_audit_at ? 100 - (p.health_score ?? 0) : 30)

export function ProjectsPage({ projects, nodes, selected, tab: rawTab, canManage, onRefresh }: ProjectsPageProps) {
  const tab: Tab = TABS.find((t) => t.value === rawTab)?.value || 'health'
  const [detail, setDetail] = useState<ProjectDetail | null>(null)
  const [error, setError] = useState('')
  const [creating, setCreating] = useState(false)
  const [query, setQuery] = useState('')
  const [sort, setSort] = useState<'trouble' | 'name'>('trouble')
  const panel = useRef<HTMLElement>(null)

  const q = query.toLowerCase()
  const shown = projects
    .filter((p) => !q || `${p.name} ${p.app_url || ''} ${p.repo_url}`.toLowerCase().includes(q))
    .sort((a, b) => (sort === 'trouble' ? trouble(b) - trouble(a) : 0) || a.name.localeCompare(b.name))
  const fallback = [...projects].sort((a, b) => trouble(b) - trouble(a) || a.name.localeCompare(b.name))[0]?.id || ''
  // Without a choice in the address, the project that needs attention most is open, and it stays open while scores move.
  const first = useRef(fallback)
  if (!projects.some((p) => p.id === first.current)) first.current = fallback
  const selectedId = projects.some((p) => p.id === selected) ? selected : first.current

  const current = useRef(selectedId)
  current.current = selectedId
  const load = useCallback(async () => {
    const id = current.current
    if (!id) return
    const res = await apiFetch<ProjectDetail>(`/api/v1/projects/${id}`)
    if (current.current === id) {
      setDetail(res)
      setError('')
    }
  }, [])

  useEffect(() => {
    setError('')
    if (!selectedId) {
      setDetail(null)
      return
    }
    const tick = () => {
      if (!document.hidden) load().catch((err) => setError(err.message))
    }
    tick()
    const timer = setInterval(tick, 20000)
    return () => clearInterval(timer)
  }, [selectedId, load])

  // Opened from another page or picked in a long list: bring the details into view.
  useEffect(() => {
    if (selected) panel.current?.scrollIntoView({ block: 'start' })
  }, [selected])

  const reload = useCallback(async () => {
    await Promise.all([load(), onRefresh()])
  }, [load, onRefresh])

  const d = detail?.project.id === selectedId ? detail : null
  const project = d?.project || projects.find((p) => p.id === selectedId)
  const origin = window.location.origin

  return (
    <div className="space-y-6">
      <PageHeader
        title="Projects"
        count={projects.length}
        actions={
          <button onClick={() => setCreating(true)} className={btnPrimary}>
            <Plus className="h-4 w-4" aria-hidden="true" /> Register project
          </button>
        }
      >
        Audit, uptime, containers, databases, deploys and secrets for each app.
      </PageHeader>

      {projects.length === 0 && (
        <div className={`${cardCls} py-10 text-center`}>
          <FolderGit2 className="mx-auto h-8 w-8 text-accent" aria-hidden="true" />
          <h2 className="mt-3 text-lg font-semibold">No project yet</h2>
          <p className="mx-auto mt-1 max-w-md text-sm text-ink-secondary">Give it a name and its live address. Nodos then finds the containers, databases and pages that belong to it.</p>
        </div>
      )}

      {projects.length > 3 && (
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-0 flex-1 basis-52 sm:max-w-xs">
            <Field label="Find a project">{(id) => <input id={id} type="search" value={query} onChange={(e) => setQuery(e.target.value)} className={inputCls} />}</Field>
          </div>
          <Segmented
            label="Sort by"
            value={sort}
            onChange={setSort}
            options={[
              { value: 'trouble', label: 'Needs attention first' },
              { value: 'name', label: 'By name' },
            ]}
          />
        </div>
      )}
      {projects.length > 0 && shown.length === 0 && <p className="text-sm text-ink-secondary">No project matches "{query}".</p>}

      <ul className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {shown.map((p) => (
          <li key={p.id}>
            <a
              href={hrefFor('projects', p.id, tab === 'health' ? '' : tab)}
              aria-current={selectedId === p.id ? 'true' : undefined}
              className={`flex h-full flex-col gap-3 rounded-[20px] border bg-canvas p-4 transition ${selectedId === p.id ? 'border-ink-primary shadow-card-float' : 'border-hairline hover:border-ink-micro'}`}
            >
              <span className="flex items-start justify-between gap-2">
                <span className="min-w-0">
                  <span className="block break-words font-semibold">{p.name}</span>
                  <span className="block truncate font-mono text-xs text-ink-secondary">{p.app_url?.replace(/^https?:\/\//, '') || 'no live address'}</span>
                </span>
                {p.last_audit_at && (
                  <span className={`shrink-0 rounded-full px-2.5 py-1 text-xs font-semibold tabular-nums ${scoreTone(p.health_score ?? 0)}`}>
                    <span className="sr-only">Audit score </span>
                    {p.health_score ?? 0}
                  </span>
                )}
              </span>
              <span className="mt-auto flex flex-wrap items-center gap-2 text-xs text-ink-secondary">
                <StatusBadge status={p.compliance_status} />
                <span className={pillCls}>{p.project_type === 'static' ? 'static' : p.environment}</span>
                <span className="ml-auto">seen {timeAgo(p.last_heartbeat_at)}</span>
              </span>
            </a>
          </li>
        ))}
      </ul>

      {project && (
        <section ref={panel} aria-label={project.name} className="min-w-0 scroll-mt-20 rounded-[24px] border border-hairline bg-surface-outer p-3 sm:p-6">
          <div className="px-1">
            <h2 className="flex flex-wrap items-center gap-2.5 text-xl font-semibold sm:text-2xl">
              <span className="min-w-0 break-words">{project.name}</span> <StatusBadge status={project.compliance_status} />
            </h2>
            <p className="mt-1 flex flex-wrap items-center gap-x-4 text-sm text-ink-secondary">
              {project.app_url && (
                <a href={project.app_url} target="_blank" rel="noopener noreferrer" className="inline-flex min-h-11 min-w-0 items-center gap-1 break-all font-semibold text-accent hover:underline">
                  {project.app_url} <ExternalLink className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                </a>
              )}
              {project.repo_url && <span className="break-all font-mono text-xs">{project.repo_url}</span>}
              {project.active_commit && (
                <span className="font-mono text-xs">
                  {project.branch} @ {project.active_commit.slice(0, 10)}
                </span>
              )}
              {project.node_ids?.length > 0 && (
                <span className="text-xs">
                  on{' '}
                  {project.node_ids.map((id, i) => (
                    <span key={id}>
                      {i > 0 && ', '}
                      <a href={hrefFor('vps', id)} className="inline-flex min-h-11 items-center underline hover:text-ink-primary">
                        {nodes.find((n) => n.id === id)?.name || id}
                      </a>
                    </span>
                  ))}
                </span>
              )}
            </p>
          </div>
          <div className="mt-3">
            <Segmented<Tab> label="Project details" options={TABS} value={tab} onChange={(t) => navigate('projects', selectedId, t)} />
          </div>

          <div className="mt-4 space-y-4">
            {error && (
              <Notice
                tone="error"
                action={
                  <button onClick={() => load().catch((err) => setError(err.message))} className={btnSecondary}>
                    Try again
                  </button>
                }
              >
                {error}
              </Notice>
            )}
            {!d && !error && (
              <p className="flex items-center gap-2 p-4 text-sm text-ink-secondary">
                <Spinner /> Loading
              </p>
            )}
            {d && tab === 'health' && <AuditPanel key={selectedId} project={d.project} audit={d.audit} trend={d.audit_trend || []} canManage={canManage} onChanged={reload} />}
            {d && tab === 'resources' && (
              <ResourcesPanel
                key={selectedId}
                project={d.project}
                endpoints={d.endpoints || []}
                containers={d.containers || []}
                databases={d.databases || []}
                errors={d.errors || []}
                metrics={d.api_metrics || []}
                onChanged={reload}
              />
            )}
            {d && tab === 'deploy' && <DeployPanel project={d.project} deployments={d.deployments || []} onChanged={() => void reload()} />}
            {d && tab === 'secrets' && <SecretsPanel key={selectedId} project={d.project} canManage={canManage} />}
            {d && tab === 'settings' && (
              <SettingsPanel
                key={selectedId}
                project={d.project}
                nodes={nodes}
                canManage={canManage}
                onChanged={reload}
                onDeleted={async () => {
                  navigate('projects')
                  await onRefresh()
                }}
              />
            )}
            {d && tab === 'sdk' && (
              <div className="space-y-4">
                <p className="text-sm text-ink-secondary">
                  The SDK sends errors, traffic and latency per route. It uses the ingest key you got when the project was registered, which starts with <span className="font-mono">{d.project.ingest_key_prefix}</span>.
                </p>
                <div className={`${cardCls} space-y-2`}>
                  <h3 className="text-base font-semibold">Go, net/http</h3>
                  <CodeBlock
                    label="Go example"
                    text={`client := nodos.New(nodos.Config{
  Endpoint:  "${origin}",
  IngestKey: os.Getenv("NODOS_INGEST_KEY"),
  ProjectID: "${d.project.id}",
})
http.ListenAndServe(":8080", client.Middleware(router))`}
                  />
                </div>
                <div className={`${cardCls} space-y-2`}>
                  <h3 className="text-base font-semibold">Node.js, Express</h3>
                  <CodeBlock
                    label="Express example"
                    text={`import { createNodosMiddleware } from './sdk/js'

app.use(createNodosMiddleware({
  endpoint: "${origin}",
  ingestKey: process.env.NODOS_INGEST_KEY!,
  projectId: "${d.project.id}",
}))`}
                  />
                </div>
              </div>
            )}
          </div>
        </section>
      )}

      {creating && (
        <CreateProjectModal
          nodes={nodes}
          onClose={() => setCreating(false)}
          onCreated={async (id) => {
            await onRefresh()
            navigate('projects', id)
          }}
        />
      )}
    </div>
  )
}
