import { useCallback, useEffect, useRef, useState } from 'react'
import { X, Copy, Check } from 'lucide-react'
import {
  ContainerRecord,
  DatabaseRecord,
  InboxPayload,
  OverviewStats,
  PageKey,
  Project,
  User,
  VPSNode,
} from './types'
import { apiFetch, getToken, setToken } from './lib/api'
import { Navbar } from './components/Navbar'
import { CommandPalette } from './components/CommandPalette'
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
import { SettingsPage } from './pages/SettingsPage'

export function App() {
  const [terminalNodeId, setTerminalNodeId] = useState<string>(
    () => new URLSearchParams(window.location.search).get('terminal')?.trim() || ''
  )
  const [user, setUser] = useState<User | null>(null)
  const [checkingAuth, setCheckingAuth] = useState(true)
  const [page, setPage] = useState<PageKey>('overview')

  const [overview, setOverview] = useState<OverviewStats | null>(null)
  const [overviewRange, setOverviewRange] = useState<'live' | '24h' | '7d'>('live')
  const overviewRangeRef = useRef<'live' | '24h' | '7d'>('live')
  const [nodes, setNodes] = useState<VPSNode[]>([])
  const [projects, setProjects] = useState<Project[]>([])
  const [containers, setContainers] = useState<ContainerRecord[]>([])
  const [databases, setDatabases] = useState<DatabaseRecord[]>([])
  const [inbox, setInbox] = useState<InboxPayload | null>(null)
  const [inboxLoading, setInboxLoading] = useState(false)
  const [inboxError, setInboxError] = useState('')

  const [wsConnected, setWsConnected] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)

  // Connect VPS modal
  const [connectOpen, setConnectOpen] = useState(false)
  const [newNodeName, setNewNodeName] = useState('')
  const [publicURLOverride, setPublicURLOverride] = useState('')
  const [enrollData, setEnrollData] = useState<{
    install_command: string
    manual_command: string
    token: string
    node_name: string
  } | null>(null)
  const [copiedCmd, setCopiedCmd] = useState(false)
  const [connectError, setConnectError] = useState('')
  const wsDebounceRef = useRef<number | null>(null)

  // Account Security (2FA TOTP & Password) modal
  const [securityOpen, setSecurityOpen] = useState(false)
  const [totpEnabled, setTotpEnabled] = useState(false)
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauth_uri: string } | null>(null)
  const [totpCode, setTotpCode] = useState('')
  const [disablePass, setDisablePass] = useState('')
  const [disableOtp, setDisableOtp] = useState('')
  const [curPass, setCurPass] = useState('')
  const [newPass, setNewPass] = useState('')
  const [secMsg, setSecMsg] = useState('')
  const [secErr, setSecErr] = useState('')
  const [copiedSecret, setCopiedSecret] = useState(false)

  const refreshInbox = useCallback(async () => {
    if (!getToken()) return
    setInboxLoading(true)
    try {
      setInbox(await apiFetch<InboxPayload>('/api/v1/inbox'))
      setInboxError('')
    } catch (err: any) {
      setInboxError(err?.message || 'request failed')
    } finally {
      setInboxLoading(false)
    }
  }, [])

  const refreshAll = useCallback(async () => {
    if (!getToken()) return
    void refreshInbox()
    try {
      const [ov, nd, pr, dk, db] = await Promise.all([
        apiFetch<OverviewStats>(`/api/v1/overview?range=${overviewRangeRef.current}`),
        apiFetch<{ items: VPSNode[] }>('/api/v1/nodes'),
        apiFetch<{ items: Project[] }>('/api/v1/projects'),
        apiFetch<{ items: ContainerRecord[] }>('/api/v1/docker/containers'),
        apiFetch<{ items: DatabaseRecord[] }>('/api/v1/databases'),
      ])
      setOverview(ov)
      setNodes(nd.items || [])
      setProjects(pr.items || [])
      setContainers(dk.items || [])
      setDatabases(db.items || [])
    } catch {
      // handled gracefully
    }
  }, [refreshInbox])

  useEffect(() => {
    overviewRangeRef.current = overviewRange
    if (!user || terminalNodeId) return
    apiFetch<OverviewStats>(`/api/v1/overview?range=${overviewRange}`)
      .then(setOverview)
      .catch(() => {})
  }, [overviewRange, terminalNodeId, user])

  useEffect(() => {
    const token = getToken()
    if (!token) {
      setCheckingAuth(false)
      return
    }
    apiFetch<User>('/api/v1/auth/me')
      .then((u) => {
        setUser(u)
      })
      .catch(() => {
        setToken('')
        setUser(null)
      })
      .finally(() => setCheckingAuth(false))
  }, [])

  useEffect(() => {
    if (!user || terminalNodeId) return
    refreshAll()
    const poll = setInterval(() => {
      if (!document.hidden) refreshAll()
    }, 15000)

    const onVisibility = () => {
      if (!document.hidden) refreshAll()
    }
    document.addEventListener('visibilitychange', onVisibility)

    let disposed = false
    let ws: WebSocket | null = null
    let reconnectTimer: number | null = null
    let attempt = 0

    const scheduleRefresh = () => {
      if (document.hidden || wsDebounceRef.current !== null) return
      wsDebounceRef.current = window.setTimeout(() => {
        wsDebounceRef.current = null
        if (!document.hidden) refreshAll()
      }, 5000)
    }

    const connect = async () => {
      if (disposed) return
      let wsToken = ''
      try {
        const res = await apiFetch<{ ticket: string }>('/api/v1/auth/ws-ticket', { method: 'POST' })
        wsToken = res.ticket
      } catch {
        if (!disposed) {
          const delay = Math.min(30000, 1000 * 2 ** attempt)
          attempt += 1
          reconnectTimer = window.setTimeout(() => void connect(), delay)
        }
        return
      }
      if (disposed) return
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      ws = new WebSocket(`${proto}//${window.location.host}/ws/live?token=${encodeURIComponent(wsToken)}`)
      ws.onopen = () => {
        if (!disposed) {
          attempt = 0
          setWsConnected(true)
        }
      }
      ws.onmessage = () => {
        if (!disposed) scheduleRefresh()
      }
      ws.onclose = () => {
        if (disposed) return
        setWsConnected(false)
        const delay = Math.min(30000, 1000 * 2 ** attempt)
        attempt += 1
        reconnectTimer = window.setTimeout(() => void connect(), delay)
      }
    }

    void connect()

    return () => {
      disposed = true
      clearInterval(poll)
      document.removeEventListener('visibilitychange', onVisibility)
      if (reconnectTimer !== null) clearTimeout(reconnectTimer)
      if (wsDebounceRef.current !== null) {
        clearTimeout(wsDebounceRef.current)
        wsDebounceRef.current = null
      }
      ws?.close()
    }
  }, [user, terminalNodeId, refreshAll])

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setSearchOpen((prev) => !prev)
      } else if (e.key === 'Escape') {
        setSearchOpen(false)
        setConnectOpen(false)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const generateBootstrap = async (e: React.FormEvent) => {
    e.preventDefault()
    setConnectError('')
    try {
      const trimmedNode = newNodeName.trim()
      const res = await apiFetch<{
        install_command: string
        manual_command: string
        token: string
      }>('/api/v1/nodes/bootstrap-token', {
        method: 'POST',
        body: JSON.stringify({ node_name: trimmedNode }),
      })
      const detected = res.install_command.match(/https?:\/\/[^/\s]+/)?.[0] || window.location.origin
      setPublicURLOverride(detected)
      setEnrollData({ ...res, node_name: trimmedNode })
    } catch (err: any) {
      setConnectError(err?.message || 'Failed to generate enrollment token')
    }
  }

  const effectivePublicURL = (publicURLOverride || window.location.origin).trim().replace(/\/+$/, '')
  const dynamicInstallCmd = enrollData
    ? `curl -sSL ${effectivePublicURL}/install.sh | sudo sh -s -- --server ${effectivePublicURL} --token ${enrollData.token}${
        enrollData.node_name ? ` --node-name ${JSON.stringify(enrollData.node_name)}` : ''
      }`
    : ''
  const dynamicManualCmd = enrollData
    ? `nodos-agent --server ${effectivePublicURL} --token ${enrollData.token}${
        enrollData.node_name ? ` --node-name ${JSON.stringify(enrollData.node_name)}` : ''
      }`
    : ''
  const isLocalOnlyURL = /^https?:\/\/(localhost|127\.0\.0\.1)(:|\/|$)/i.test(effectivePublicURL)

  if (checkingAuth) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas text-sm text-ink-secondary">
        Loading Nodos Control Plane...
      </div>
    )
  }

  if (!user) {
    return <LoginPage onSuccess={(u) => setUser(u)} />
  }

  if (terminalNodeId) {
    return (
      <FullTerminalPage
        nodeId={terminalNodeId}
        onExit={() => {
          setTerminalNodeId('')
          const u = new URL(window.location.href)
          u.searchParams.delete('terminal')
          window.history.replaceState({}, '', u.pathname + u.search)
        }}
      />
    )
  }

  const openSecurity = () => {
    setSecMsg('')
    setSecErr('')
    setTotpSetup(null)
    setTotpCode('')
    setDisablePass('')
    setDisableOtp('')
    setCurPass('')
    setNewPass('')
    setSecurityOpen(true)
    apiFetch<{ enabled: boolean }>('/api/v1/auth/totp/status')
      .then((r) => setTotpEnabled(r.enabled))
      .catch(() => {})
  }

  const inboxItems = inbox?.items || []
  const notifyMissing = inboxItems.some((it) => it.id === 'setup:notify')
  const weakPassword = inboxItems.some((it) => it.id === 'security:default-password')

  return (
    <div className="min-h-screen overflow-x-hidden bg-canvas pb-16">
      <Navbar
        activePage={page}
        onNavigate={setPage}
        onOpenConnectVPS={() => {
          setEnrollData(null)
          setConnectError('')
          setNewNodeName('')
          setConnectOpen(true)
        }}
        onOpenSearch={() => setSearchOpen(true)}
        onOpenSecurity={openSecurity}
        onLogout={() => {
          setToken('')
          setUser(null)
        }}
        wsConnected={wsConnected}
        user={user}
        inboxCount={inboxItems.filter((it) => it.severity !== 'info').length}
        inboxCritical={inbox?.counts?.critical || 0}
      />

      <main className="mx-auto mt-5 max-w-[1440px] px-3 sm:mt-8 sm:px-6">
        {weakPassword && (
          <div role="alert" className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-[16px] border border-danger-line bg-danger-soft px-4 py-3 text-sm text-danger">
            <span>An admin account still uses the published default password. Anyone who finds this page can log in.</span>
            <button
              onClick={openSecurity}
              className="min-h-11 rounded-[12px] bg-danger px-4 font-semibold text-white transition hover:brightness-110 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger"
            >
              Change password
            </button>
          </div>
        )}
        {notifyMissing && page !== 'settings' && (
          <div role="status" className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-[16px] border border-warn-line bg-warn-soft px-4 py-3 text-sm text-warn-ink">
            <span>No notification channel is set, so nobody hears about outages, failed backups or failed deploys.</span>
            <button
              onClick={() => setPage('settings')}
              className="min-h-11 rounded-[12px] border border-warn-line bg-canvas px-4 font-semibold text-ink-primary transition hover:bg-surface-outer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
            >
              Set up notifications
            </button>
          </div>
        )}
        {page === 'overview' && (
          <OverviewPage
            stats={overview}
            range={overviewRange}
            onRangeChange={setOverviewRange}
            onNavigate={setPage}
            onRefresh={refreshAll}
            onOpenConnectVPS={() => {
              setEnrollData(null)
              setConnectError('')
              setConnectOpen(true)
            }}
          />
        )}
        {page === 'vps' && (
          <VpsFleetPage
            nodes={nodes}
            onRefresh={refreshAll}
            onOpenConnectVPS={() => {
              setEnrollData(null)
              setConnectError('')
              setConnectOpen(true)
            }}
          />
        )}
        {page === 'projects' && (
          <ProjectsPage projects={projects} nodes={nodes} onRefresh={refreshAll} />
        )}
        {page === 'docker' && (
          <DockerPage containers={containers} nodes={nodes} projects={projects} onRefresh={refreshAll} />
        )}
        {page === 'databases' && (
          <DatabasesPage
            databases={databases}
            nodes={nodes}
            projects={projects}
            onRefresh={refreshAll}
          />
        )}
        {page === 'apis' && <ApisPage projects={projects} />}
        {page === 'alerts' && <AlertsAuditPage />}
        {page === 'inbox' && (
          <InboxPage
            inbox={inbox}
            loading={inboxLoading}
            error={inboxError}
            onRefresh={() => void refreshInbox()}
            onNavigate={setPage}
            onOpenSecurity={openSecurity}
          />
        )}
        {page === 'settings' && <SettingsPage onSaved={() => void refreshInbox()} />}
      </main>

      <CommandPalette
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        onNavigate={setPage}
        nodes={nodes}
        projects={projects}
        containers={containers}
        databases={databases}
      />

      {/* Connect VPS Modal */}
      {connectOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-xs">
          <div className="w-full max-w-xl rounded-[28px] border border-hairline bg-canvas p-7 shadow-card-float">
            <div className="flex items-start justify-between">
              <div>
                <h3 className="text-xl font-semibold text-ink-primary">Connect Linux VPS</h3>
                <p className="mt-1 text-xs text-ink-secondary">
                  Outbound-only connection via nodos-agent. No inbound firewall ports required.
                </p>
              </div>
              <button
                onClick={() => setConnectOpen(false)}
                className="flex h-9 w-9 items-center justify-center rounded-[12px] bg-surface-tile text-ink-secondary hover:bg-hairline hover:text-ink-primary"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {!enrollData ? (
              <form onSubmit={generateBootstrap} className="mt-5 space-y-4">
                <div>
                  <label className="block text-xs font-medium text-ink-secondary">
                    VPS Node Name (optional, defaults to server hostname)
                  </label>
                  <input
                    value={newNodeName}
                    onChange={(e) => setNewNodeName(e.target.value)}
                    placeholder="e.g. vps-sgp-prod-01"
                    className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                  />
                </div>
                {connectError && (
                  <div className="rounded-[12px] border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                    {connectError}
                  </div>
                )}
                <button
                  type="submit"
                  className="w-full rounded-[14px] bg-vermilion py-3 text-sm font-semibold text-white"
                >
                  Generate One-Time Enrollment Command
                </button>
              </form>
            ) : (
              <div className="mt-5 space-y-4">
                <div>
                  <label className="block text-xs font-medium text-ink-secondary">
                    Control Plane Public URL (reachable from target VPS)
                  </label>
                  <input
                    value={publicURLOverride}
                    onChange={(e) => setPublicURLOverride(e.target.value)}
                    placeholder="https://nodos.yourdomain.com or http://203.0.113.10:8080"
                    className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-3.5 py-2 font-mono text-xs text-ink-primary"
                  />
                  {isLocalOnlyURL && (
                    <div className="mt-2 rounded-[12px] border border-amber bg-amber/20 px-3 py-2 text-xs text-ink-primary">
                      Remote VPS hosts cannot reach <code className="font-mono">127.0.0.1</code> or{' '}
                      <code className="font-mono">localhost</code>. Replace the URL above with your reachable server IP/domain, or open a reverse SSH tunnel (<code className="font-mono">ssh -R 18080:127.0.0.1:18080 target-vps</code>) while keeping <code className="font-mono">127.0.0.1:18080</code>.
                    </div>
                  )}
                </div>

                <div>
                  <div className="mb-1.5 flex items-center justify-between text-xs font-medium text-ink-secondary">
                    <span>Option 1: Install as systemd service</span>
                    <button
                      onClick={() => {
                        navigator.clipboard.writeText(dynamicInstallCmd)
                        setCopiedCmd(true)
                        setTimeout(() => setCopiedCmd(false), 1500)
                      }}
                      className="inline-flex items-center gap-1 font-medium text-vermilion"
                    >
                      {copiedCmd ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      {copiedCmd ? 'Copied' : 'Copy'}
                    </button>
                  </div>
                  <pre className="overflow-auto rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary">
                    {dynamicInstallCmd}
                  </pre>
                </div>

                <div>
                  <div className="mb-1.5 text-xs font-medium text-ink-secondary">
                    Option 2: Run compiled nodos-agent binary directly
                  </div>
                  <pre className="overflow-auto rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary">
                    {dynamicManualCmd}
                  </pre>
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {securityOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-xs">
          <div className="w-full max-w-lg rounded-[28px] border border-hairline bg-canvas p-6 shadow-card-float">
            <div className="flex items-start justify-between">
              <div>
                <h3 className="text-lg font-semibold text-ink-primary">Account Security</h3>
                <p className="text-xs text-ink-secondary">
                  Configure Authenticator 2FA (TOTP) and update your control plane password.
                </p>
              </div>
              <button
                onClick={() => setSecurityOpen(false)}
                className="rounded-full bg-surface-tile p-1.5 text-ink-secondary hover:text-ink-primary"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {secErr && (
              <div className="mt-4 rounded-[12px] border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                {secErr}
              </div>
            )}
            {secMsg && (
              <div className="mt-4 rounded-[12px] border border-emerald/30 bg-emerald/10 px-3 py-2 text-xs text-emerald">
                {secMsg}
              </div>
            )}

            <div className="mt-5 space-y-5">
              <div className="rounded-[18px] border border-hairline bg-surface-outer p-4">
                <div className="flex items-center justify-between">
                  <div>
                    <div className="text-sm font-semibold text-ink-primary">Authenticator 2FA (TOTP)</div>
                    <div className="text-xs text-ink-secondary">
                      Status: <span className={totpEnabled ? 'font-semibold text-emerald' : 'font-semibold text-ink-primary'}>{totpEnabled ? 'Enabled' : 'Disabled'}</span>
                    </div>
                  </div>
                  {!totpEnabled && !totpSetup && (
                    <button
                      onClick={async () => {
                        setSecErr('')
                        setSecMsg('')
                        try {
                          const res = await apiFetch<{ secret: string; otpauth_uri: string }>('/api/v1/auth/totp/setup', { method: 'POST' })
                          setTotpSetup(res)
                        } catch (err: any) {
                          setSecErr(err.message || 'Failed to start 2FA setup')
                        }
                      }}
                      className="rounded-[12px] bg-vermilion px-3.5 py-1.5 text-xs font-semibold text-white"
                    >
                      Enable 2FA
                    </button>
                  )}
                </div>

                {!totpEnabled && totpSetup && (
                  <div className="mt-3 space-y-3 border-t border-hairline pt-3">
                    <div className="text-xs text-ink-secondary">
                      Add this key to Google Authenticator, Bitwarden, or 1Password (SHA1, 6 digits, 30s):
                    </div>
                    <div className="flex items-center justify-between gap-2 rounded-[12px] border border-hairline bg-canvas px-3 py-2">
                      <code className="truncate font-mono text-xs text-ink-primary">{totpSetup.secret}</code>
                      <button
                        type="button"
                        onClick={() => {
                          navigator.clipboard.writeText(totpSetup.secret)
                          setCopiedSecret(true)
                          setTimeout(() => setCopiedSecret(false), 1500)
                        }}
                        className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-vermilion"
                      >
                        {copiedSecret ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                        {copiedSecret ? 'Copied' : 'Copy'}
                      </button>
                    </div>
                    <div className="flex gap-2">
                      <input
                        type="text"
                        inputMode="numeric"
                        maxLength={6}
                        placeholder="Enter 6-digit code"
                        value={totpCode}
                        onChange={(e) => setTotpCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
                        className="flex-1 rounded-[12px] border border-hairline bg-canvas px-3 py-2 font-mono text-sm text-ink-primary"
                      />
                      <button
                        type="button"
                        onClick={async () => {
                          setSecErr('')
                          setSecMsg('')
                          try {
                            await apiFetch('/api/v1/auth/totp/enable', {
                              method: 'POST',
                              body: JSON.stringify({ otp: totpCode }),
                            })
                            setTotpEnabled(true)
                            setTotpSetup(null)
                            setTotpCode('')
                            setSecMsg('Authenticator 2FA enabled.')
                          } catch (err: any) {
                            setSecErr(err.message || 'Invalid code')
                          }
                        }}
                        className="rounded-[12px] bg-dark-base px-4 py-2 text-xs font-semibold text-white"
                      >
                        Verify & Activate
                      </button>
                    </div>
                  </div>
                )}

                {totpEnabled && (
                  <form
                    onSubmit={async (e) => {
                      e.preventDefault()
                      setSecErr('')
                      setSecMsg('')
                      try {
                        await apiFetch('/api/v1/auth/totp/disable', {
                          method: 'POST',
                          body: JSON.stringify({ password: disablePass, otp: disableOtp }),
                        })
                        setTotpEnabled(false)
                        setDisablePass('')
                        setDisableOtp('')
                        setSecMsg('Authenticator 2FA disabled.')
                      } catch (err: any) {
                        setSecErr(err.message || 'Failed to disable 2FA')
                      }
                    }}
                    className="mt-3 grid grid-cols-1 gap-2 border-t border-hairline pt-3 sm:grid-cols-3"
                  >
                    <input
                      type="password"
                      required
                      placeholder="Current password"
                      value={disablePass}
                      onChange={(e) => setDisablePass(e.target.value)}
                      className="rounded-[12px] border border-hairline bg-canvas px-3 py-2 text-xs text-ink-primary"
                    />
                    <input
                      type="text"
                      inputMode="numeric"
                      maxLength={6}
                      required
                      placeholder="6-digit OTP"
                      value={disableOtp}
                      onChange={(e) => setDisableOtp(e.target.value.replace(/\D/g, '').slice(0, 6))}
                      className="rounded-[12px] border border-hairline bg-canvas px-3 py-2 font-mono text-xs text-ink-primary"
                    />
                    <button
                      type="submit"
                      className="rounded-[12px] border border-vermilion/40 bg-canvas px-3 py-2 text-xs font-semibold text-vermilion hover:bg-vermilion hover:text-white"
                    >
                      Disable 2FA
                    </button>
                  </form>
                )}
              </div>

              <form
                onSubmit={async (e) => {
                  e.preventDefault()
                  setSecErr('')
                  setSecMsg('')
                  try {
                    await apiFetch('/api/v1/auth/password', {
                      method: 'POST',
                      body: JSON.stringify({ current_password: curPass, new_password: newPass }),
                    })
                    setCurPass('')
                    setNewPass('')
                    setSecMsg('Password updated successfully.')
                    void refreshInbox()
                  } catch (err: any) {
                    setSecErr(err.message || 'Failed to update password')
                  }
                }}
                className="space-y-3 rounded-[18px] border border-hairline bg-surface-outer p-4"
              >
                <div className="text-sm font-semibold text-ink-primary">Change Password</div>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <input
                    type="password"
                    required
                    placeholder="Current password"
                    value={curPass}
                    onChange={(e) => setCurPass(e.target.value)}
                    className="rounded-[12px] border border-hairline bg-canvas px-3 py-2 text-xs text-ink-primary"
                  />
                  <input
                    type="password"
                    required
                    minLength={10}
                    placeholder="New password (min 10 chars)"
                    value={newPass}
                    onChange={(e) => setNewPass(e.target.value)}
                    className="rounded-[12px] border border-hairline bg-canvas px-3 py-2 text-xs text-ink-primary"
                  />
                </div>
                <button
                  type="submit"
                  className="rounded-[12px] bg-dark-base px-4 py-2 text-xs font-semibold text-white"
                >
                  Update Password
                </button>
              </form>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
export default App
