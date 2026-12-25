import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Box, Database, FileText, FolderGit2, LucideIcon, Moon, Plus, Search, Server, UserRound } from 'lucide-react'
import { ContainerRecord, DatabaseRecord, Project, VPSNode } from '../types'
import { navigate, PAGES } from '../lib/route'
import { setTheme, useTheme } from '../lib/theme'

interface CommandPaletteProps {
  onClose: () => void
  onOpenConnectVPS: () => void
  onOpenAccount: () => void
  nodes: VPSNode[]
  projects: Project[]
  containers: ContainerRecord[]
  databases: DatabaseRecord[]
}

interface Entry {
  key: string
  group: string
  label: string
  sub: string
  icon: LucideIcon
  run: () => void
}

const MAX_SHOWN = 40

export function CommandPalette({ onClose, onOpenConnectVPS, onOpenAccount, nodes, projects, containers, databases }: CommandPaletteProps) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const { dark } = useTheme()
  const listId = useId()

  useEffect(() => {
    const d = dialog.current
    if (d && !d.open) d.showModal()
    return () => d?.close()
  }, [])

  const all = useMemo<Entry[]>(
    () => [
      ...PAGES.map((p) => ({ key: `page:${p.key}`, group: 'Page', label: p.label, sub: p.hint, icon: FileText, run: () => navigate(p.key) })),
      ...projects.flatMap((p) => [
        { key: `project:${p.id}`, group: 'Project', label: p.name, sub: p.app_url || p.slug, icon: FolderGit2, run: () => navigate('projects', p.id) },
        { key: `deploy:${p.id}`, group: 'Action', label: `Deploy ${p.name}`, sub: 'Open the deploy tab', icon: FolderGit2, run: () => navigate('projects', p.id, 'deploy') },
      ]),
      ...nodes.flatMap((n) => [
        { key: `vps:${n.id}`, group: 'VPS', label: n.name, sub: `${n.status}, ${n.hostname}`, icon: Server, run: () => navigate('vps', n.id) },
        { key: `term:${n.id}`, group: 'Action', label: `Terminal on ${n.name}`, sub: 'Open the terminal tab', icon: Server, run: () => navigate('vps', n.id, 'terminal') },
      ]),
      ...containers.map((c) => ({ key: `ct:${c.id}`, group: 'Container', label: c.name, sub: `${c.state}, ${c.image}`, icon: Box, run: () => navigate('docker', c.id) })),
      ...databases.map((d) => ({ key: `db:${d.id}`, group: 'Database', label: d.name, sub: `${d.engine}, ${d.db_name}`, icon: Database, run: () => navigate('databases', d.id) })),
      { key: 'connect', group: 'Action', label: 'Connect a VPS', sub: 'Create the install command', icon: Plus, run: onOpenConnectVPS },
      { key: 'theme', group: 'Action', label: dark ? 'Switch to the light theme' : 'Switch to the dark theme', sub: 'Appearance', icon: Moon, run: () => setTheme(dark ? 'light' : 'dark') },
      { key: 'account', group: 'Action', label: 'Your account', sub: 'Password, two-step sign-in, sessions', icon: UserRound, run: onOpenAccount },
    ],
    [nodes, projects, containers, databases, dark, onOpenConnectVPS, onOpenAccount]
  )

  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const items = all
    .filter((it) => {
      const text = `${it.label} ${it.sub} ${it.group}`.toLowerCase()
      return words.every((w) => text.includes(w))
    })
    // A name that starts with what was typed comes before one that merely mentions it.
    .sort((a, b) => Number(b.label.toLowerCase().startsWith(query.toLowerCase())) - Number(a.label.toLowerCase().startsWith(query.toLowerCase())))
    .slice(0, MAX_SHOWN)
  const at = Math.min(active, items.length - 1)

  useEffect(() => {
    document.getElementById(`${listId}-${at}`)?.scrollIntoView({ block: 'nearest' })
  }, [at, listId])

  const choose = (it?: Entry) => {
    if (!it) return
    onClose()
    it.run()
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (items.length) setActive((at + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      choose(items[at])
    }
  }

  return (
    <dialog
      ref={dialog}
      aria-label="Search"
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClick={(e) => {
        if (e.target === dialog.current) onClose()
      }}
      className="mx-auto mt-[10dvh] w-[calc(100%-1.5rem)] max-w-xl overflow-hidden rounded-[20px] border border-hairline bg-canvas p-0 text-ink-primary shadow-card-float backdrop:bg-black/50"
    >
      <div className="flex items-center gap-3 border-b border-hairline px-4 py-2">
        <Search className="h-4 w-4 shrink-0 text-ink-micro" aria-hidden="true" />
        <input
          autoFocus
          role="combobox"
          aria-label="Search pages, projects, servers, containers and databases"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={at >= 0 ? `${listId}-${at}` : undefined}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setActive(0)
          }}
          onKeyDown={onKeyDown}
          placeholder="Go to a project, server, container or page"
          className="min-w-0 flex-1 bg-transparent text-base focus-visible:outline-none"
        />
        <button type="button" onClick={onClose} className="rounded-[10px] px-2 text-sm text-ink-secondary hover:bg-surface-tile">
          Close
        </button>
      </div>
      <ul id={listId} role="listbox" aria-label="Results" className="max-h-[56dvh] overflow-y-auto p-2">
        {items.length === 0 && <li className="px-3 py-8 text-center text-sm text-ink-secondary">Nothing matches "{query}".</li>}
        {items.map((it, i) => (
          <li
            key={it.key}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={i === at}
            onClick={() => choose(it)}
            onPointerMove={() => i !== at && setActive(i)}
            className={`flex min-h-12 cursor-pointer items-center gap-3 rounded-[12px] px-3 py-1.5 ${i === at ? 'bg-surface-tile' : ''}`}
          >
            <it.icon className="h-4 w-4 shrink-0 text-ink-secondary" aria-hidden="true" />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-medium">{it.label}</span>
              <span className="block truncate text-xs text-ink-secondary">{it.sub}</span>
            </span>
            <span className="shrink-0 text-xs text-ink-secondary">{it.group}</span>
          </li>
        ))}
      </ul>
    </dialog>
  )
}
