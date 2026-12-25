import { useEffect, useState } from 'react'
import { ChevronDown, LogOut, Moon, Plus, Search, Sun, UserRound, Wifi, WifiOff } from 'lucide-react'
import { PageKey, User } from '../types'
import { hrefFor, PAGES } from '../lib/route'
import { setTheme, useTheme } from '../lib/theme'
import { NodosLogo } from './NodosLogo'

interface NavbarProps {
  activePage: PageKey
  onOpenConnectVPS: () => void
  onOpenSearch: () => void
  onOpenAccount: () => void
  onLogout: () => void
  wsConnected: boolean
  user: User
  /** Number shown next to a page, and whether it is urgent. */
  badges: Partial<Record<PageKey, { count: number; critical: boolean }>>
}

const iconBtn = 'flex h-11 w-11 shrink-0 items-center justify-center rounded-[12px] bg-surface-outer text-ink-secondary transition hover:bg-surface-tile hover:text-ink-primary active:scale-95'

export function Navbar({ activePage, onOpenConnectVPS, onOpenSearch, onOpenAccount, onLogout, wsConnected, user, badges }: NavbarProps) {
  const [menuOpen, setMenuOpen] = useState(false)
  const { dark } = useTheme()
  const isMac = /Mac|iPhone|iPad/.test(navigator.userAgent)
  const current = PAGES.find((p) => p.key === activePage)
  const urgent = Object.values(badges).reduce((n, b) => n + (b?.critical ? 1 : 0), 0)

  useEffect(() => setMenuOpen(false), [activePage])

  return (
    <header className="sticky top-2 z-40 mx-auto max-w-[1440px] px-3 sm:top-4 sm:px-6">
      <div className="rounded-[20px] border border-hairline bg-canvas/95 px-2 py-2 text-ink-primary shadow-card-float backdrop-blur-md sm:px-4">
        <div className="flex items-center gap-1.5 sm:gap-2">
          <a href={hrefFor('overview')} aria-label="Nodos, overview" className="flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 rounded-[12px] transition hover:bg-surface-tile sm:px-2">
            <NodosLogo variant="tension-arc" size={28} />
            <span className="hidden text-lg font-semibold tracking-tight sm:inline">nodos</span>
          </a>

          {/* Below lg the pages live in this menu; from lg on they are a row of their own. */}
          <button
            type="button"
            aria-expanded={menuOpen}
            aria-controls="main-nav"
            onClick={() => setMenuOpen((v) => !v)}
            className="flex h-11 min-w-0 flex-1 items-center justify-between gap-2 rounded-[12px] bg-surface-outer px-3 text-sm font-semibold transition hover:bg-surface-tile lg:hidden"
          >
            <span className="truncate">
              <span className="sr-only">Menu, now on </span>
              {current?.label}
            </span>
            <span className="flex items-center gap-1.5">
              {urgent > 0 && <span className="h-2 w-2 rounded-full bg-vermilion" role="img" aria-label="Something needs attention" />}
              <ChevronDown className={`h-4 w-4 transition ${menuOpen ? 'rotate-180' : ''}`} aria-hidden="true" />
            </span>
          </button>

          <span role="status" className="hidden items-center gap-1.5 rounded-full bg-surface-outer px-2.5 py-1.5 text-xs text-ink-secondary lg:flex">
            {wsConnected ? <Wifi className="h-3.5 w-3.5 text-ok" aria-hidden="true" /> : <WifiOff className="h-3.5 w-3.5 text-warn-ink" aria-hidden="true" />}
            {wsConnected ? 'Live updates' : 'Updates every 15s'}
          </span>
          <span className="hidden flex-1 lg:block" />

          <button type="button" onClick={onOpenSearch} aria-label="Search" aria-keyshortcuts="Control+K Meta+K" className={`${iconBtn} lg:w-auto lg:gap-2 lg:px-3`}>
            <Search className="h-4 w-4" aria-hidden="true" />
            <span className="hidden text-sm lg:inline">Search</span>
            <kbd className="hidden rounded border border-hairline bg-canvas px-1.5 py-0.5 font-mono text-xs lg:inline">{isMac ? '⌘K' : 'Ctrl K'}</kbd>
          </button>
          <button type="button" onClick={onOpenConnectVPS} className="hidden h-11 items-center gap-1.5 rounded-[12px] bg-vermilion px-3.5 text-sm font-semibold text-white transition hover:brightness-90 active:scale-95 sm:flex">
            <Plus className="h-4 w-4" aria-hidden="true" /> Connect VPS
          </button>
          <button
            type="button"
            onClick={() => setTheme(dark ? 'light' : 'dark')}
            aria-label={dark ? 'Use the light theme' : 'Use the dark theme'}
            title={dark ? 'Light theme' : 'Dark theme'}
            className={`${iconBtn} hidden sm:flex`}
          >
            {dark ? <Sun className="h-4 w-4" aria-hidden="true" /> : <Moon className="h-4 w-4" aria-hidden="true" />}
          </button>
          <button type="button" onClick={onOpenAccount} aria-label={`Your account, ${user.email}`} title="Your account" className={iconBtn}>
            <UserRound className="h-4 w-4" aria-hidden="true" />
          </button>
          <button type="button" onClick={onLogout} aria-label="Sign out" title="Sign out" className={`${iconBtn} hidden sm:flex`}>
            <LogOut className="h-4 w-4" aria-hidden="true" />
          </button>
        </div>

        <nav id="main-nav" aria-label="Main" className={`${menuOpen ? 'grid' : 'hidden'} mt-2 max-h-[calc(100dvh-6rem)] grid-cols-2 gap-1 overflow-y-auto rounded-[14px] bg-surface-outer p-1 sm:grid-cols-3 lg:flex lg:max-h-none lg:flex-wrap lg:overflow-visible`}>
          {PAGES.map((item) => {
            const active = activePage === item.key
            const badge = badges[item.key]
            return (
              <a
                key={item.key}
                href={hrefFor(item.key)}
                aria-current={active ? 'page' : undefined}
                aria-label={badge && badge.count > 0 ? `${item.label}, ${badge.count} open` : undefined}
                onClick={() => setMenuOpen(false)}
                className={`inline-flex min-h-11 min-w-11 items-center justify-between gap-1.5 whitespace-nowrap rounded-[11px] px-3 text-sm font-medium transition lg:flex-1 lg:justify-center ${
                  active ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary hover:bg-canvas/60 hover:text-ink-primary'
                }`}
              >
                {item.label}
                {badge && badge.count > 0 && (
                  <span className={`min-w-5 rounded-full px-1.5 text-center text-xs font-semibold leading-5 ${badge.critical ? 'bg-vermilion text-white' : 'bg-ink-secondary text-canvas'}`}>
                    {badge.count > 99 ? '99+' : badge.count}
                  </span>
                )}
              </a>
            )
          })}
          <button
            type="button"
            onClick={() => {
              setMenuOpen(false)
              onOpenConnectVPS()
            }}
            className="col-span-2 flex min-h-11 items-center justify-center gap-1.5 rounded-[11px] bg-vermilion px-3 text-sm font-semibold text-white sm:hidden"
          >
            <Plus className="h-4 w-4" aria-hidden="true" /> Connect VPS
          </button>
        </nav>
      </div>
    </header>
  )
}
