import { useSyncExternalStore } from 'react'
import { PageKey } from '../types'

export const PAGES: { key: PageKey; label: string; hint: string }[] = [
  { key: 'overview', label: 'Overview', hint: 'Fleet health and incidents' },
  { key: 'inbox', label: 'Inbox', hint: 'What needs you, worst first' },
  { key: 'security', label: 'Security', hint: 'Servers, projects, sign-ins' },
  { key: 'vps', label: 'VPS', hint: 'Metrics, processes, terminal' },
  { key: 'projects', label: 'Projects', hint: 'Audit, deploy, secrets' },
  { key: 'docker', label: 'Docker', hint: 'Containers and Compose' },
  { key: 'databases', label: 'Databases', hint: 'Backups, restore, SQL' },
  { key: 'apis', label: 'APIs', hint: 'Uptime checks, outages, errors' },
  { key: 'alerts', label: 'Alerts', hint: 'Rules, mute windows, audit log' },
  { key: 'settings', label: 'Settings', hint: 'Notifications and schedules' },
]

/** Where the visitor is, taken from the address: #/projects/<id>/<tab>. */
export interface Route {
  page: PageKey
  id: string
  tab: string
}

export type Navigate = (page: PageKey, id?: string, tab?: string) => void

function parse(hash: string): Route {
  const [page = '', id = '', tab = ''] = hash
    .replace(/^#\/?/, '')
    .split('/')
    .map((part) => {
      try {
        return decodeURIComponent(part)
      } catch {
        return ''
      }
    })
  const known = PAGES.some((p) => p.key === page)
  return known ? { page: page as PageKey, id: id === '-' ? '' : id, tab } : { page: 'overview', id: '', tab: '' }
}

export function hrefFor(page: PageKey, id = '', tab = ''): string {
  let out = `#/${page}`
  if (id || tab) out += `/${encodeURIComponent(id || '-')}`
  if (tab) out += `/${encodeURIComponent(tab)}`
  return out
}

export const navigate: Navigate = (page, id, tab) => {
  const next = hrefFor(page, id, tab)
  if (next !== window.location.hash) window.location.hash = next
}

export function useRoute(): Route {
  const hash = useSyncExternalStore(
    (fn) => {
      window.addEventListener('hashchange', fn)
      return () => window.removeEventListener('hashchange', fn)
    },
    () => window.location.hash
  )
  return parse(hash)
}
