import { Search, LogOut, Plus, Wifi, WifiOff, ShieldCheck } from 'lucide-react'
import { PageKey, User } from '../types'
import { NodosLogo } from './NodosLogo'

interface NavbarProps {
  activePage: PageKey
  onNavigate: (page: PageKey) => void
  onOpenConnectVPS: () => void
  onOpenSearch: () => void
  onOpenSecurity: () => void
  onLogout: () => void
  wsConnected: boolean
  user: User
}

const NAV_ITEMS: { key: PageKey; label: string }[] = [
  { key: 'overview', label: 'Overview' },
  { key: 'vps', label: 'VPS Fleet' },
  { key: 'projects', label: 'Projects' },
  { key: 'docker', label: 'Docker' },
  { key: 'databases', label: 'Databases' },
  { key: 'apis', label: 'APIs' },
  { key: 'alerts', label: 'Alerts' },
]

export function Navbar({
  activePage,
  onNavigate,
  onOpenConnectVPS,
  onOpenSearch,
  onOpenSecurity,
  onLogout,
  wsConnected,
  user,
}: NavbarProps) {
  return (
    <header className="sticky top-2 z-40 mx-auto max-w-[1440px] px-3 sm:top-4 sm:px-6">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[20px] border border-hairline bg-canvas/95 px-3 py-2 text-ink-primary shadow-card-float backdrop-blur-md sm:gap-3 sm:px-4 sm:py-2.5">
        <button
          onClick={() => onNavigate('overview')}
          className="group flex shrink-0 items-center gap-2 text-left sm:gap-2.5"
        >
          <span className="flex h-8 w-8 items-center justify-center rounded-[10px] bg-surface-outer transition-transform duration-300 group-hover:scale-105">
            <NodosLogo variant="tension-arc" size={24} />
          </span>
          <span className="text-base font-semibold tracking-tight text-ink-primary sm:text-lg">nodos</span>
        </button>

        <nav className="no-scrollbar order-3 flex w-full items-center gap-1 overflow-x-auto rounded-full bg-surface-outer p-1 lg:order-2 lg:w-auto">
          {NAV_ITEMS.map((item) => {
            const active = activePage === item.key
            return (
              <button
                key={item.key}
                onClick={() => onNavigate(item.key)}
                className={`shrink-0 whitespace-nowrap rounded-full px-3 py-1.5 text-xs font-medium transition-all sm:px-3.5 sm:text-sm ${
                  active
                    ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                    : 'text-ink-secondary hover:text-ink-primary'
                }`}
              >
                {item.label}
              </button>
            )
          })}
        </nav>

        <div className="order-2 flex shrink-0 items-center gap-1.5 sm:gap-2 lg:order-3">
          <div
            title={wsConnected ? 'Live stream active' : 'Reconnecting'}
            className="hidden items-center gap-1.5 rounded-full bg-surface-outer px-2.5 py-1.5 text-xs text-ink-secondary sm:flex"
          >
            {wsConnected ? (
              <>
                <Wifi className="h-3.5 w-3.5 text-emerald" />
                <span>Live</span>
              </>
            ) : (
              <>
                <WifiOff className="h-3.5 w-3.5 text-[#9a6700]" />
                <span>Sync</span>
              </>
            )}
          </div>

          <button
            onClick={onOpenSearch}
            title="Search (⌘K)"
            className="flex h-8 items-center gap-1.5 rounded-[12px] bg-surface-outer px-2.5 text-xs text-ink-secondary transition hover:bg-surface-tile hover:text-ink-primary sm:px-3 sm:py-1.5"
          >
            <Search className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">Search</span>
            <kbd className="hidden rounded border border-hairline bg-canvas px-1.5 py-0.5 font-mono text-xs text-ink-micro sm:inline">
              ⌘K
            </kbd>
          </button>

          <button
            onClick={onOpenConnectVPS}
            className="flex h-8 items-center gap-1 rounded-[12px] bg-vermilion px-2.5 text-xs font-semibold text-white transition hover:brightness-110 sm:h-auto sm:gap-1.5 sm:px-3.5 sm:py-1.5 sm:text-sm"
          >
            <Plus className="h-3.5 w-3.5" />
            <span className="sm:hidden">VPS</span>
            <span className="hidden sm:inline">Connect VPS</span>
          </button>

          <button
            onClick={onOpenSecurity}
            title="Account security & 2FA"
            className="flex h-8 w-8 items-center justify-center rounded-[12px] bg-surface-outer text-ink-secondary transition hover:bg-surface-tile hover:text-emerald"
          >
            <ShieldCheck className="h-4 w-4" />
          </button>

          <button
            onClick={onLogout}
            title={`Signed in as ${user.email}`}
            className="flex h-8 w-8 items-center justify-center rounded-[12px] bg-surface-outer text-ink-secondary transition hover:bg-surface-tile hover:text-vermilion"
          >
            <LogOut className="h-4 w-4" />
          </button>
        </div>
      </div>
    </header>
  )
}
