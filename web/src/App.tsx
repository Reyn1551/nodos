import { useCallback, useEffect, useRef, useState } from 'react'
import { ContainerRecord, DatabaseRecord, InboxPayload, OverviewStats, Project, SecurityOverview, User, VPSNode } from './types'
import { ApiError, apiFetch, getToken, SESSION_ENDED, setToken, timeAgo } from './lib/api'
import { navigate, PAGES, useRoute } from './lib/route'
import { Navbar } from './components/Navbar'
import { CommandPalette } from './components/CommandPalette'
import { AccountModal } from './components/AccountModal'
import { ConnectVpsModal } from './components/ConnectVpsModal'
import { btnPrimary, btnSecondary, Notice, Spinner } from './components/ui'
import { LoginPage } from './pages/LoginPage'
import { OverviewPage } from './pages/OverviewPage'
import { VpsFleetPage } from './pages/VpsFleetPage'
import { ProjectsPage } from './pages/ProjectsPage'
import { DockerPage } from './pages/DockerPage'
import { DatabasesPage } from './pages/DatabasesPage'
import { ApisPage } from './pages/ApisPage'
import { AlertsAuditPage } from './pages/AlertsAuditPage'
import { FullTerminalPage } from './pages/FullTerminalPage'
import { InboxPage } from './pages/InboxPage'
import { SecurityPage } from './pages/SecurityPage'
import { SettingsPage } from './pages/SettingsPage'

const POLL_MS = 15000

type Range = 'live' | '24h' | '7d'

export function App() {
  const [terminalNodeId, setTerminalNodeId] = useState<string>(() => new URLSearchParams(window.location.search).get('terminal')?.trim() || '')
  const [user, setUser] = useState<User | null>(null)
  const [authState, setAuthState] = useState<'checking' | 'offline' | 'done'>('checking')
  const [sessionEnded, setSessionEnded] = useState(false)
  const route = useRoute()

  const [overview, setOverview] = useState<OverviewStats | null>(null)
  const [overviewRange, setOverviewRange] = useState<Range>('live')
  const overviewRangeRef = useRef<Range>('live')
  const [nodes, setNodes] = useState<VPSNode[]>([])
  const [projects, setProjects] = useState<Project[]>([])
  const [containers, setContainers] = useState<ContainerRecord[]>([])
  const [databases, setDatabases] = useState<DatabaseRecord[]>([])
  const [inbox, setInbox] = useState<InboxPayload | null>(null)
  const [security, setSecurity] = useState<SecurityOverview | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  // Set while the data on screen could not be refreshed.
  const [stale, setStale] = useState<{ since: string; reason: string } | null>(null)
  const lastGood = useRef('')

  const [wsConnected, setWsConnected] = useState(false)
  const [dialog, setDialog] = useState<'search' | 'connect' | 'account' | null>(null)
  const closeDialog = useCallback(() => setDialog(null), [])
  const openConnect = useCallback(() => setDialog('connect'), [])
  const openAccount = useCallback(() => setDialog('account'), [])

  const refreshAll = useCallback(async () => {
    if (!getToken()) return
    setRefreshing(true)
    try {
      const [ov, nd, pr, dk, db, ib, sec] = await Promise.all([
        apiFetch<OverviewStats>(`/api/v1/overview?range=${overviewRangeRef.current}`),
        apiFetch<{ items: VPSNode[] }>('/api/v1/nodes'),
        apiFetch<{ items: Project[] }>('/api/v1/projects'),
        apiFetch<{ items: ContainerRecord[] }>('/api/v1/docker/containers'),
        apiFetch<{ items: DatabaseRecord[] }>('/api/v1/databases'),
        apiFetch<InboxPayload>('/api/v1/inbox'),
        apiFetch<SecurityOverview>('/api/v1/security'),
      ])
      setOverview(ov)
      setNodes(nd.items || [])
      setProjects(pr.items || [])
      setContainers(dk.items || [])
      setDatabases(db.items || [])
      setInbox(ib)
      setSecurity(sec)
      setLoaded(true)
      setStale(null)
      lastGood.current = new Date().toISOString()
    } catch (err: any) {
      setStale({ since: lastGood.current, reason: err?.message || 'request failed' })
    } finally {
      setRefreshing(false)
    }
  }, [])

  const changeRange = (r: Range) => {
    overviewRangeRef.current = r
    setOverviewRange(r)
    void refreshAll()
  }

  const checkAuth = useCallback(async () => {
    if (!getToken()) {
      setAuthState('done')
      return
    }
    setAuthState('checking')
    try {
      setUser(await apiFetch<User>('/api/v1/auth/me'))
      setAuthState('done')
    } catch (err) {
      // Only a real refusal ends the session. An unreachable server does not.
      const refused = err instanceof ApiError && err.status === 401
      if (refused) setToken('')
      setAuthState(refused ? 'done' : 'offline')
    }
  }, [])

  useEffect(() => {
    void checkAuth()
  }, [checkAuth])

  useEffect(() => {
    const onEnded = () => {
      setUser(null)
      setDialog(null)
      setSessionEnded(true)
    }
    window.addEventListener(SESSION_ENDED, onEnded)
    return () => window.removeEventListener(SESSION_ENDED, onEnded)
  }, [])

  useEffect(() => {
    if (!user || terminalNodeId) return
    void refreshAll()
    const refreshIfVisible = () => {
      if (!document.hidden) void refreshAll()
    }
    const poll = setInterval(refreshIfVisible, POLL_MS)
    document.addEventListener('visibilitychange', refreshIfVisible)

    let disposed = false
    let ws: WebSocket | null = null
    let reconnectTimer = 0
    let debounce = 0
    let attempt = 0

    const reconnect = () => {
      if (disposed) return
      reconnectTimer = window.setTimeout(() => void connect(), Math.min(30000, 1000 * 2 ** attempt))
      attempt += 1
    }
    const connect = async () => {
      try {
        const { ticket } = await apiFetch<{ ticket: string }>('/api/v1/auth/ws-ticket', { method: 'POST' })
        if (disposed) return
        const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
        ws = new WebSocket(`${proto}//${window.location.host}/ws/live?token=${encodeURIComponent(ticket)}`)
      } catch {
        reconnect()
        return
      }
      ws.onopen = () => {
        if (disposed) return
        attempt = 0
        setWsConnected(true)
      }
      ws.onmessage = () => {
        if (disposed || debounce) return
        debounce = window.setTimeout(() => {
          debounce = 0
          refreshIfVisible()
        }, 5000)
      }
      ws.onclose = () => {
        if (disposed) return
        setWsConnected(false)
        reconnect()
      }
    }
    void connect()

    return () => {
      disposed = true
      clearInterval(poll)
      clearTimeout(reconnectTimer)
      clearTimeout(debounce)
      document.removeEventListener('visibilitychange', refreshIfVisible)
      ws?.close()
    }
  }, [user, terminalNodeId, refreshAll])

  useEffect(() => {
    if (!user) return
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setDialog((d) => (d === 'search' ? null : d === null ? 'search' : d))
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [user])

  const attention = (inbox?.items || []).filter((it) => it.severity !== 'info').length
  useEffect(() => {
    const label = PAGES.find((p) => p.key === route.page)?.label
    document.title = user ? `${attention > 0 ? `(${attention}) ` : ''}${label} | Nodos` : 'Sign in | Nodos'
  }, [route.page, attention, user])

  useEffect(() => {
    // A page opened at one item scrolls to that item itself.
    if (!window.location.hash.split('/')[2]) window.scrollTo(0, 0)
  }, [route.page])

  const logout = async () => {
    setDialog(null)
    // The server forgets the session too. If it cannot be reached, signing out here still works.
    await apiFetch('/api/v1/auth/logout', { method: 'POST' }).catch(() => {})
    setToken('')
    setSessionEnded(false)
    setUser(null)
  }

  if (authState !== 'done') {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-4 bg-canvas p-6 text-center text-sm text-ink-secondary">
        {authState === 'checking' ? (
          <p className="flex items-center gap-2">
            <Spinner /> Loading Nodos
          </p>
        ) : (
          <>
            <p>The Nodos server does not answer. You are still signed in.</p>
            <button onClick={() => void checkAuth()} className={btnPrimary}>
              Try again
            </button>
          </>
        )}
      </div>
    )
  }

  if (!user) {
    return (
      <LoginPage
        notice={sessionEnded ? 'Your session ended. Sign in again to continue where you were.' : ''}
        onSuccess={(u) => {
          setSessionEnded(false)
          setUser(u)
        }}
      />
    )
  }

  if (terminalNodeId) {
    return (
      <FullTerminalPage
        nodeId={terminalNodeId}
        onExit={() => {
          setTerminalNodeId('')
          const u = new URL(window.location.href)
          u.searchParams.delete('terminal')
          window.history.replaceState({}, '', u.pathname + u.search + u.hash)
        }}
      />
    )
  }

  const inboxItems = inbox?.items || []
  const notifyMissing = inboxItems.some((it) => it.id === 'setup:notify')
  const weakPassword = inboxItems.some((it) => it.id === 'security:default-password')
  const canManage = user.role === 'owner' || user.role === 'admin'
  const refresh = () => void refreshAll()

  return (
    <div className="min-h-screen bg-canvas pb-16 pt-2 sm:pt-4">
      <a href="#main" onClick={(e) => { e.preventDefault(); document.getElementById('main')?.focus() }} className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-[12px] focus:bg-canvas focus:px-4 focus:py-3">
        Skip to content
      </a>
      <Navbar
        activePage={route.page}
        onOpenConnectVPS={openConnect}
        onOpenSearch={() => setDialog('search')}
        onOpenAccount={openAccount}
        onLogout={() => void logout()}
        wsConnected={wsConnected}
        user={user}
        badges={{
          inbox: { count: attention, critical: (inbox?.counts?.critical || 0) > 0 },
          security: { count: (security?.counts?.critical || 0) + (security?.counts?.warning || 0), critical: (security?.counts?.critical || 0) > 0 },
        }}
      />

      <main id="main" tabIndex={-1} className="mx-auto mt-5 max-w-[1440px] space-y-4 px-3 outline-none sm:mt-8 sm:px-6">
        {stale && (
          <Notice
            tone="warn"
            action={
              <button onClick={refresh} disabled={refreshing} className={btnSecondary}>
                {refreshing && <Spinner />} Try now
              </button>
            }
          >
            {stale.reason}. {stale.since ? `What you see is from ${timeAgo(stale.since)}.` : 'Nothing could be loaded yet.'}
          </Notice>
        )}
        {weakPassword && (
          <Notice
            tone="error"
            action={
              <button onClick={openAccount} className={btnPrimary}>
                Change password
              </button>
            }
          >
            An admin account still uses the published default password. Anyone who finds this page can sign in.
          </Notice>
        )}
        {notifyMissing && route.page !== 'settings' && (
          <Notice
            tone="warn"
            action={
              <button onClick={() => navigate('settings')} className={btnSecondary}>
                Set up notifications
              </button>
            }
          >
            No notification channel is set, so nobody hears about outages, failed backups or failed deploys.
          </Notice>
        )}

        {!loaded ? (
          !stale && (
            <p className="flex items-center gap-2 p-6 text-sm text-ink-secondary">
              <Spinner /> Loading
            </p>
          )
        ) : (
          <>
            {route.page === 'overview' && (
              <OverviewPage stats={overview} security={security} range={overviewRange} onRangeChange={changeRange} onRefresh={refresh} onOpenConnectVPS={openConnect} />
            )}
            {route.page === 'inbox' && <InboxPage inbox={inbox} loading={refreshing} onRefresh={refreshAll} onOpenAccount={openAccount} />}
            {route.page === 'security' && <SecurityPage data={security} tab={route.tab} focusId={route.id} canManage={canManage} onRefresh={refreshAll} onOpenAccount={openAccount} />}
            {route.page === 'vps' && (
              <VpsFleetPage nodes={nodes} security={security} selected={route.id} tab={route.tab} canManage={canManage} onRefresh={refreshAll} onOpenConnectVPS={openConnect} />
            )}
            {route.page === 'projects' && <ProjectsPage projects={projects} nodes={nodes} selected={route.id} tab={route.tab} canManage={canManage} onRefresh={refreshAll} />}
            {route.page === 'docker' && <DockerPage containers={containers} nodes={nodes} projects={projects} focusId={route.id} tab={route.tab} onRefresh={refreshAll} />}
            {route.page === 'databases' && (
              <DatabasesPage databases={databases} nodes={nodes} projects={projects} selected={route.id} tab={route.tab} canManage={canManage} onRefresh={refreshAll} />
            )}
            {route.page === 'apis' && <ApisPage projects={projects} selected={route.id} />}
            {route.page === 'alerts' && <AlertsAuditPage tab={route.tab} nodes={nodes} canManage={canManage} />}
            {route.page === 'settings' && <SettingsPage onSaved={refresh} />}
          </>
        )}
      </main>

      {dialog === 'search' && (
        <CommandPalette onClose={closeDialog} onOpenConnectVPS={openConnect} onOpenAccount={openAccount} nodes={nodes} projects={projects} containers={containers} databases={databases} />
      )}
      {dialog === 'connect' && <ConnectVpsModal onClose={closeDialog} />}
      {dialog === 'account' && <AccountModal user={user} onClose={closeDialog} onChanged={refresh} onLogout={() => void logout()} />}
    </div>
  )
}
export default App
