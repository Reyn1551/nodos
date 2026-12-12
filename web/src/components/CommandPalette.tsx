import { useEffect, useState } from 'react'
import { Search, Server, FolderGit2, Box, Database, X } from 'lucide-react'
import { PageKey, VPSNode, Project, ContainerRecord, DatabaseRecord } from '../types'

interface CommandPaletteProps {
  open: boolean
  onClose: () => void
  onNavigate: (page: PageKey) => void
  nodes: VPSNode[]
  projects: Project[]
  containers: ContainerRecord[]
  databases: DatabaseRecord[]
}

export function CommandPalette({
  open,
  onClose,
  onNavigate,
  nodes,
  projects,
  containers,
  databases,
}: CommandPaletteProps) {
  const [query, setQuery] = useState('')

  useEffect(() => {
    if (!open) setQuery('')
  }, [open])

  if (!open) return null

  const q = query.trim().toLowerCase()
  const items = [
    { group: 'Pages', label: 'Overview Dashboard', sub: 'Fleet health & incidents', page: 'overview' as PageKey, icon: 'page' },
    { group: 'Pages', label: 'VPS Fleet', sub: 'Nodes, metrics, terminal', page: 'vps' as PageKey, icon: 'vps' },
    { group: 'Pages', label: 'Project Hub', sub: 'Compliance, deploy, env vault', page: 'projects' as PageKey, icon: 'project' },
    { group: 'Pages', label: 'Docker Studio', sub: 'Containers & Compose', page: 'docker' as PageKey, icon: 'docker' },
    { group: 'Pages', label: 'Database Center', sub: 'Backups, restore & SQL runner', page: 'databases' as PageKey, icon: 'db' },
    { group: 'Pages', label: 'API & Service Monitor', sub: 'Uptime, SSL, SDK APM', page: 'apis' as PageKey, icon: 'page' },
    { group: 'Pages', label: 'Alerts & Audit Log', sub: 'Rules, maintenance, trail', page: 'alerts' as PageKey, icon: 'page' },
    ...nodes.map((n) => ({ group: 'VPS Nodes', label: n.name, sub: `${n.status} · ${n.hostname}`, page: 'vps' as PageKey, icon: 'vps' })),
    ...projects.map((p) => ({ group: 'Projects', label: p.name, sub: `${p.compliance_status} · ${p.environment}`, page: 'projects' as PageKey, icon: 'project' })),
    ...containers.slice(0, 12).map((c) => ({ group: 'Containers', label: c.name, sub: `${c.state} · ${c.image}`, page: 'docker' as PageKey, icon: 'docker' })),
    ...databases.map((d) => ({ group: 'Databases', label: d.name, sub: `${d.engine} · ${d.db_name}`, page: 'databases' as PageKey, icon: 'db' })),
  ].filter((it) => !q || it.label.toLowerCase().includes(q) || it.sub.toLowerCase().includes(q))

  const renderIcon = (kind: string) => {
    switch (kind) {
      case 'vps':
        return <Server className="h-4 w-4 text-vermilion" />
      case 'project':
        return <FolderGit2 className="h-4 w-4 text-emerald" />
      case 'docker':
        return <Box className="h-4 w-4 text-violet" />
      case 'db':
        return <Database className="h-4 w-4 text-[#9a6700]" />
      default:
        return <Search className="h-4 w-4 text-ink-secondary" />
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/20 px-4 pt-24 backdrop-blur-xs"
      onClick={onClose}
    >
      <div
        className="w-full max-w-xl overflow-hidden rounded-[24px] border border-hairline bg-canvas shadow-card-float"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-3 border-b border-hairline px-5 py-3.5">
          <Search className="h-4 w-4 text-ink-micro" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Jump to VPS, project, container, database, or page..."
            className="flex-1 text-sm text-ink-primary placeholder:text-ink-micro focus:outline-none"
          />
          <button
            onClick={onClose}
            className="flex h-7 w-7 items-center justify-center rounded-[10px] bg-surface-tile text-ink-secondary hover:text-ink-primary"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>

        <div className="max-h-[360px] overflow-y-auto p-2">
          {items.length === 0 ? (
            <div className="px-4 py-8 text-center text-sm text-ink-secondary">
              No matching resources found.
            </div>
          ) : (
            items.slice(0, 14).map((it, idx) => (
              <button
                key={idx}
                onClick={() => {
                  onNavigate(it.page)
                  onClose()
                }}
                className="flex w-full items-center justify-between rounded-[14px] px-3.5 py-2.5 text-left transition hover:bg-surface-outer"
              >
                <div className="flex items-center gap-3">
                  <span className="flex h-8 w-8 items-center justify-center rounded-[10px] bg-surface-tile">
                    {renderIcon(it.icon)}
                  </span>
                  <div>
                    <div className="text-sm font-medium text-ink-primary">{it.label}</div>
                    <div className="text-xs text-ink-secondary">{it.sub}</div>
                  </div>
                </div>
                <span className="rounded-full bg-surface-tile px-2.5 py-0.5 text-[11px] text-ink-secondary">
                  {it.group}
                </span>
              </button>
            ))
          )}
        </div>
      </div>
    </div>
  )
}
