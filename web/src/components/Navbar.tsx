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
  inboxCount: number
  inboxCritical: number
}

const NAV_ITEMS: { key: PageKey; label: string }[] = [
  { key: 'overview', label: 'Overview' },
  { key: 'inbox', label: 'Inbox' },
  { key: 'vps', label: 'VPS Fleet' },
  { key: 'projects', label: 'Projects' },
  { key: 'docker', label: 'Docker' },
  { key: 'databases', label: 'Databases' },
  { key: 'apis', label: 'APIs' },
  { key: 'alerts', label: 'Alerts' },
  { key: 'settings', label: 'Settings' },
]

// Shared focus ring so keyboard users always see where they are.
const focusRing = 'focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion'
const iconBtn = `flex h-11 w-11 items-center justify-center rounded-[12px] bg-surface-outer text-ink-secondary transition hover:bg-surface-tile active:scale-95 ${focusRing}`

export function Navbar({
  activePage,
  onNavigate,
  onOpenConnectVPS,
  onOpenSearch,
  onOpenSecurity,
  onLogout,
  wsConnected,
  user,
  inboxCount,
  inboxCritical,
}: NavbarProps) {
  return (
    <header className="relative z-40 mx-auto mt-2 max-w-[1440px] px-3 sm:sticky sm:top-4 sm:mt-0 sm:px-6">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[20px] border border-hairline bg-canvas/95 px-3 py-2 text-ink-primary shadow-card-float backdrop-blur-md sm:gap-3 sm:px-4 sm:py-2.5">
        <button
          onClick={() => onNavigate('overview')}
          aria-label="Nodos home"
          className={`group flex min-h-11 shrink-0 items-center gap-2 rounded-[12px] text-left sm:gap-2.5 ${focusRing}`}
        >
          <span className="flex h-8 w-8 items-center justify-center rounded-[10px] bg-surface-outer transition-transform duration-300 group-hover:scale-105">
            <NodosLogo variant="tension-arc" size={24} />
          </span>
          <span className="text-base font-semibold tracking-tight text-ink-primary sm:text-lg">nodos</span>
        </button>

        {/* Items wrap onto a second row on narrow screens instead of hiding behind a scroll. */}
        <nav
          aria-label="Main"
          className="order-3 flex w-full flex-wrap items-center gap-1 rounded-[16px] bg-surface-outer p-1 xl:order-2 xl:w-auto"
        >
          {NAV_ITEMS.map((item) => {
            const active = activePage === item.key
            const badge = item.key === 'inbox' && inboxCount > 0 ? inboxCount : 0
            return (
              <button
                key={item.key}
                onClick={() => onNavigate(item.key)}
                aria-current={active ? 'page' : undefined}
                className={`inline-flex min-h-11 items-center gap-1.5 whitespace-nowrap rounded-[12px] px-3 text-sm font-medium transition-colors active:scale-[0.98] ${focusRing} ${
                  active
                    ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                    : 'text-ink-secondary hover:bg-canvas/60 hover:text-ink-primary'
                }`}
              >
                {item.label}
                {badge > 0 && (
                  <span
                    aria-label={`${badge} open item${badge === 1 ? '' : 's'}`}
                    className={`min-w-5 rounded-full px-1.5 text-center text-xs font-semibold leading-5 text-white ${
                      inboxCritical > 0 ? 'bg-vermilion' : 'bg-ink-secondary'
                    }`}
                  >
                    {badge > 99 ? '99+' : badge}
                  </span>
                )}
              </button>
            )
          })}
        </nav>

        <div className="order-2 flex shrink-0 items-center gap-1.5 sm:gap-2 xl:order-3">
          <div
            role="status"
            title={wsConnected ? 'Live stream active' : 'Reconnecting'}
            className="hidden items-center gap-1.5 rounded-full bg-surface-outer px-2.5 py-1.5 text-xs text-ink-secondary sm:flex"
          >
            {wsConnected ? (
              <>
                <Wifi className="h-3.5 w-3.5 text-emerald" aria-hidden="true" />
                <span>Live</span>
              </>
            ) : (
              <>
                <WifiOff className="h-3.5 w-3.5 text-[#9a6700]" aria-hidden="true" />
                <span>Sync</span>
              </>
            )}
          </div>

          <button
            onClick={onOpenSearch}
            aria-label="Search (Ctrl+K)"
            className={`flex h-11 min-w-11 items-center justify-center gap-1.5 rounded-[12px] bg-surface-outer px-3 text-xs text-ink-secondary transition hover:bg-surface-tile hover:text-ink-primary active:scale-95 ${focusRing}`}
          >
            <Search className="h-4 w-4" aria-hidden="true" />
            <span className="hidden sm:inline">Search</span>
            <kbd className="hidden rounded border border-hairline bg-canvas px-1.5 py-0.5 font-mono text-xs text-ink-micro md:inline">
              ⌘K
            </kbd>
          </button>

          <button
            onClick={onOpenConnectVPS}
            className={`flex h-11 items-center gap-1 rounded-[12px] bg-vermilion px-3 text-sm font-semibold text-white transition hover:brightness-110 active:scale-95 sm:gap-1.5 sm:px-3.5 ${focusRing}`}
          >
            <Plus className="h-4 w-4" aria-hidden="true" />
            <span className="sm:hidden">VPS</span>
            <span className="hidden sm:inline">Connect VPS</span>
          </button>

          <button onClick={onOpenSecurity} aria-label="Account security and 2FA" title="Account security and 2FA" className={`${iconBtn} hover:text-emerald`}>
            <ShieldCheck className="h-4 w-4" aria-hidden="true" />
          </button>

          <button onClick={onLogout} aria-label={`Sign out ${user.email}`} title={`Signed in as ${user.email}`} className={`${iconBtn} hover:text-vermilion`}>
            <LogOut className="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
      </div>
    </header>
  )
}
