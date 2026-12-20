import { useEffect, useState } from 'react'
import { Database, Download, Play, Plus, Activity, Trash2 } from 'lucide-react'
import { DBBackup, DatabaseRecord, Project, VPSNode } from '../types'
import { BackupProgress, BackupRow } from '../components/BackupRow'
import { apiFetch, formatBytes, timeAgo } from '../lib/api'
import { StatusBadge } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'

interface DatabasesPageProps {
  databases: DatabaseRecord[]
  nodes: VPSNode[]
  projects: Project[]
  onRefresh: () => void
}

export function DatabasesPage({
  databases,
  nodes,
  projects,
  onRefresh,
}: DatabasesPageProps) {
  const [selectedId, setSelectedId] = useState(databases[0]?.id || '')
  const [projectFilter, setProjectFilter] = useState<string>('all')
  const [backups, setBackups] = useState<DBBackup[]>([])
  const [tab, setTab] = useState<'backups' | 'query'>('backups')
  const [sqlText, setSqlText] = useState('SELECT table_name FROM information_schema.tables LIMIT 20;')
  const [sqlResult, setSqlResult] = useState('')
  const [restoreTarget, setRestoreTarget] = useState<DBBackup | null>(null)
  const [backingUp, setBackingUp] = useState(false)
  const [backupElapsedSec, setBackupElapsedSec] = useState(0)
  const [cronInput, setCronInput] = useState('')
  const [savingCron, setSavingCron] = useState(false)
  const [nextRun, setNextRun] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<DatabaseRecord | null>(null)
  const [msg, setMsg] = useState('')
  const [dbErr, setDbErr] = useState('')
  const [discovering, setDiscovering] = useState(false)
  const [checkingHealth, setCheckingHealth] = useState(false)
  const [assigningProject, setAssigningProject] = useState(false)

  // Add DB Modal
  const [showAdd, setShowAdd] = useState(false)
  const [name, setName] = useState('')
  const [engine, setEngine] = useState('postgres')
  const [nodeId, setNodeId] = useState(nodes[0]?.id || '')
  const [projectId, setProjectId] = useState('')
  const [dbName, setDbName] = useState('')
  const [username, setUsername] = useState('postgres')
  const [password, setPassword] = useState('')

  const projectMap = new Map(projects.map((p) => [p.id, p]))
  const filteredDBs = databases.filter((d) => {
    if (projectFilter === 'all') return true
    if (projectFilter === 'unassigned') return !d.project_id || !projectMap.has(d.project_id)
    return d.project_id === projectFilter
  })

  useEffect(() => {
    if (filteredDBs.length > 0 && !filteredDBs.some((d) => d.id === selectedId)) {
      setSelectedId(filteredDBs[0].id)
    } else if (filteredDBs.length === 0) {
      setSelectedId('')
      setBackups([])
    }
  }, [databases, projectFilter, selectedId])

  const selectedDB = filteredDBs.find((d) => d.id === selectedId) || null

  useEffect(() => {
    setCronInput(selectedDB?.backup_cron || '')
  }, [selectedDB?.id, selectedDB?.backup_cron])

  const loadBackups = async (id: string) => {
    if (!id) return
    const res = await apiFetch<{ items: DBBackup[] }>(`/api/v1/databases/${id}/backups`)
    setBackups(res.items || [])
  }

  useEffect(() => {
    if (selectedId) loadBackups(selectedId).catch(() => {})
    setNextRun('')
  }, [selectedId])

  const handleDiscoverDatabases = async () => {
    setDbErr('')
    setMsg('')
    setDiscovering(true)
    try {
      const res = await apiFetch<{ added_count: number; total_count: number }>(
        '/api/v1/databases/discover',
        { method: 'POST' }
      )
      setMsg(`Auto-detected ${res.added_count} new database(s) · ${res.total_count} monitored.`)
      onRefresh()
    } catch (err: any) {
      setDbErr(err?.message || 'Failed to auto-detect databases')
    } finally {
      setDiscovering(false)
    }
  }

  const handleCheckHealth = async () => {
    if (!selectedDB) return
    setDbErr('')
    setMsg('')
    setCheckingHealth(true)
    try {
      const res = await apiFetch<{ database: DatabaseRecord; health?: { detail?: string; status?: string } }>(
        `/api/v1/databases/${selectedDB.id}/health`,
        { method: 'POST' }
      )
      setMsg(res.health?.detail || `Status: ${res.database.status}`)
      onRefresh()
    } catch (err: any) {
      setDbErr(err?.message || 'Live database health check failed')
    } finally {
      setCheckingHealth(false)
    }
  }

  const handleAssignProject = async (nextProjectId: string) => {
    if (!selectedDB) return
    setDbErr('')
    setMsg('')
    setAssigningProject(true)
    try {
      await apiFetch(`/api/v1/databases/${selectedDB.id}/project`, {
        method: 'PATCH',
        body: JSON.stringify({ project_id: nextProjectId }),
      })
      setMsg(nextProjectId ? 'Database project link updated.' : 'Database unlinked from project.')
      onRefresh()
    } catch (err: any) {
      setDbErr(err?.message || 'Failed to update database project link')
    } finally {
      setAssigningProject(false)
    }
  }

  const handleDeleteDB = async () => {
    if (!deleteTarget) return
    setDbErr('')
    setMsg('')
    try {
      await apiFetch(`/api/v1/databases/${deleteTarget.id}`, { method: 'DELETE' })
      setMsg(`Removed database registration "${deleteTarget.name}".`)
      setDeleteTarget(null)
      onRefresh()
    } catch (err: any) {
      setDbErr(err?.message || 'Failed to delete database')
    }
  }

  const handleCreateDB = async (e: React.FormEvent) => {
    e.preventDefault()
    setDbErr('')
    try {
      await apiFetch('/api/v1/databases', {
        method: 'POST',
        body: JSON.stringify({
          name,
          engine,
          node_id: nodeId,
          project_id: projectId,
          db_name: dbName,
          username,
          password,
        }),
      })
      setShowAdd(false)
      setName('')
      setDbName('')
      setPassword('')
      onRefresh()
    } catch (err: any) {
      setDbErr(err?.message || 'Failed to register database')
    }
  }

  const triggerBackup = async () => {
    if (!selectedDB) return
    setDbErr('')
    setMsg('')
    setBackupElapsedSec(0)
    setBackingUp(true)
    try {
      const res = await apiFetch<{ backup?: DBBackup }>(
        `/api/v1/databases/${selectedDB.id}/backups`,
        { method: 'POST' }
      )
      if (res.backup?.status === 'failed') {
        setDbErr(res.backup.error_msg || 'Backup snapshot failed.')
      } else {
        const sizeLabel = res.backup?.size_bytes ? ` (${formatBytes(res.backup.size_bytes)})` : ''
        setMsg(`Backup created${res.backup?.verified ? ' and verified' : ''}${sizeLabel}.`)
      }
      onRefresh()
    } catch (err: any) {
      setDbErr('Backup failed: ' + err.message)
    } finally {
      setBackingUp(false)
      await loadBackups(selectedDB.id).catch(() => {})
    }
  }

  useEffect(() => {
    if (!backingUp) return
    setBackupElapsedSec(0)
    const id = window.setInterval(() => {
      setBackupElapsedSec((s) => s + 1)
    }, 1000)
    return () => window.clearInterval(id)
  }, [backingUp])

  const saveSchedule = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!selectedDB) return
    setDbErr('')
    setMsg('')
    setSavingCron(true)
    try {
      const res = await apiFetch<{ next_run?: string }>(`/api/v1/databases/${selectedDB.id}/schedule`, {
        method: 'PATCH',
        body: JSON.stringify({ backup_cron: cronInput.trim() }),
      })
      setNextRun(res.next_run || '')
      setMsg(cronInput.trim() ? 'Backup schedule saved.' : 'Automatic backups turned off.')
      onRefresh()
    } catch (err: any) {
      setDbErr('Schedule not saved: ' + err.message)
    } finally {
      setSavingCron(false)
    }
  }

  const runReadOnlyQuery = async () => {
    if (!selectedDB) return
    setSqlResult('')
    try {
      const res = await apiFetch<{ stdout?: string; error?: string }>(
        `/api/v1/databases/${selectedDB.id}/query`,
        {
          method: 'POST',
          body: JSON.stringify({ query: sqlText }),
        }
      )
      setSqlResult(res.stdout || res.error || 'Query executed.')
    } catch (err: any) {
      setSqlResult('Blocked / Error: ' + err.message)
    }
  }

  const unassignedCount = databases.filter((d) => !d.project_id || !projectMap.has(d.project_id)).length

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-medium tracking-tight text-ink-primary sm:text-3xl">
            Database Center <span className="text-ink-display-muted">({databases.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Auto-detected databases per project, live health checks, encrypted backups, rollback, and read-only SQL inspection.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            onClick={handleDiscoverDatabases}
            disabled={discovering}
            className="inline-flex items-center gap-1.5 rounded-[14px] border border-hairline bg-canvas px-4 py-2 text-xs font-semibold text-ink-primary transition hover:bg-surface-tile disabled:opacity-50"
          >
            <Database className={`h-3.5 w-3.5 text-vermilion ${discovering ? 'animate-spin' : ''}`} />
            {discovering ? 'Scanning...' : 'Auto-Detect Databases'}
          </button>
          <button
            onClick={() => {
              setDbErr('')
              setShowAdd(true)
            }}
            className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
          >
            <Plus className="h-3.5 w-3.5" /> Register Database
          </button>
        </div>
      </div>

      {dbErr && !showAdd && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {dbErr}
        </div>
      )}
      {msg && (
        <div className="rounded-[16px] bg-emerald/15 px-4 py-3 text-xs font-medium text-[#1b7a46]">
          {msg}
        </div>
      )}

      {/* Project Filter Pills */}
      <div className="no-scrollbar flex max-w-full items-center gap-1.5 overflow-x-auto rounded-full bg-surface-tile p-1 text-xs font-medium">
        <button
          onClick={() => setProjectFilter('all')}
          className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
            projectFilter === 'all' ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
          }`}
        >
          All Projects ({databases.length})
        </button>
        {projects.map((p) => {
          const cnt = databases.filter((d) => d.project_id === p.id).length
          return (
            <button
              key={p.id}
              onClick={() => setProjectFilter(p.id)}
              className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                projectFilter === p.id ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
              }`}
            >
              {p.name} ({cnt})
            </button>
          )
        })}
        {unassignedCount > 0 && (
          <button
            onClick={() => setProjectFilter('unassigned')}
            className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
              projectFilter === 'unassigned' ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary'
            }`}
          >
            Unassigned ({unassignedCount})
          </button>
        )}
      </div>

      <div className="grid gap-4 md:grid-cols-3">
        {filteredDBs.length === 0 ? (
          <div className="col-span-full rounded-[24px] border border-hairline bg-surface-outer p-6 text-center text-sm text-ink-secondary sm:p-8">
            No databases in this filter yet. Click <span className="font-semibold">Auto-Detect Databases</span> to scan running Postgres, MySQL, MariaDB, Redis, or MongoDB containers on your VPS.
          </div>
        ) : (
          filteredDBs.map((db) => {
            const linkedProj = db.project_id ? projectMap.get(db.project_id) : undefined
            const connPct = db.max_conns > 0 ? Math.min(100, Math.round((db.active_conns / db.max_conns) * 100)) : 0
            return (
              <div
                key={db.id}
                onClick={() => setSelectedId(db.id)}
                className={`min-w-0 cursor-pointer rounded-[24px] border p-4 transition sm:p-5 ${
                  selectedId === db.id
                    ? 'border-dark-base bg-canvas shadow-card-float'
                    : 'border-hairline bg-canvas hover:border-ink-micro'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <Database className="h-4 w-4 shrink-0 text-vermilion" />
                      <span className="truncate text-base font-semibold">{db.name}</span>
                    </div>
                    <div className="mt-1 truncate font-mono text-xs text-ink-micro">
                      {db.engine} · {db.db_name} ({db.node_name || db.node_id})
                    </div>
                  </div>
                  <StatusBadge status={db.status} />
                </div>

                {linkedProj && (
                  <div className="mt-2">
                    <span className="rounded-full bg-surface-tile px-2.5 py-0.5 text-[11px] font-medium text-ink-primary">
                      {linkedProj.name}
                    </span>
                  </div>
                )}

                <div className="mt-4 space-y-2 text-xs">
                  <div className="flex items-center justify-between font-mono text-[11px] text-ink-secondary">
                    <span>Connections</span>
                    <span>
                      {db.active_conns}/{db.max_conns} ({connPct}%)
                    </span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-surface-tile">
                    <div
                      className={`h-full rounded-full ${connPct >= 85 ? 'bg-vermilion' : 'bg-emerald'}`}
                      style={{ width: `${Math.max(4, connPct)}%` }}
                    />
                  </div>
                  <div className="flex items-center justify-between font-mono text-[11px] text-ink-secondary">
                    <span>Cache Hit</span>
                    <span>{db.cache_hit_ratio.toFixed(1)}%</span>
                  </div>
                </div>

                <div className="mt-3 flex justify-between border-t border-hairline pt-3 text-xs text-ink-micro">
                  <span>Size: {formatBytes(db.size_bytes)}</span>
                  <span>Backup: {timeAgo(db.last_backup_at)}</span>
                </div>
              </div>
            )
          })
        )}
      </div>

      {selectedDB && (
        <div className="min-w-0 rounded-[24px] border border-hairline bg-surface-outer p-4 sm:rounded-[32px] sm:p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="truncate text-xl font-semibold">{selectedDB.name}</h2>
                <StatusBadge status={selectedDB.status} />
              </div>
              <p className="mt-0.5 truncate font-mono text-xs text-ink-secondary">
                {selectedDB.engine}://{selectedDB.host}:{selectedDB.port}/{selectedDB.db_name} · Cron: {selectedDB.backup_cron}
              </p>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <select
                value={selectedDB.project_id || ''}
                disabled={assigningProject}
                onChange={(e) => handleAssignProject(e.target.value)}
                className="rounded-full border border-hairline bg-canvas px-3 py-1.5 text-xs font-medium text-ink-primary"
              >
                <option value="">Unassigned Project</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
              <button
                onClick={handleCheckHealth}
                disabled={checkingHealth}
                className="inline-flex items-center gap-1.5 rounded-full border border-hairline bg-canvas px-3.5 py-1.5 text-xs font-semibold text-ink-primary hover:bg-surface-tile disabled:opacity-50"
              >
                <Activity className={`h-3.5 w-3.5 text-emerald ${checkingHealth ? 'animate-spin' : ''}`} />
                {checkingHealth ? 'Checking...' : 'Check Live Health'}
              </button>
              <button
                onClick={() => setDeleteTarget(selectedDB)}
                title="Delete database registration"
                className="inline-flex items-center gap-1 rounded-full border border-hairline bg-canvas px-3 py-1.5 text-xs font-medium text-ink-secondary hover:border-vermilion/40 hover:text-vermilion"
              >
                <Trash2 className="h-3.5 w-3.5" /> Delete
              </button>
              <div className="flex rounded-full bg-surface-tile p-1 text-xs font-medium">
                <button
                  onClick={() => setTab('backups')}
                  className={`min-h-11 rounded-full px-3.5 ${
                    tab === 'backups'
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary'
                  }`}
                >
                  Backups & Rollback
                </button>
                <button
                  onClick={() => setTab('query')}
                  className={`min-h-11 rounded-full px-3.5 ${
                    tab === 'query'
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary'
                  }`}
                >
                  Read-Only SQL Runner
                </button>
              </div>
            </div>
          </div>

          {tab === 'backups' ? (
            <div className="mt-5 space-y-4">
              <div className="flex flex-wrap items-end justify-between gap-3 rounded-[20px] bg-canvas p-4">
                <form onSubmit={saveSchedule} className="flex min-w-0 flex-1 flex-wrap items-end gap-2">
                  <div className="min-w-[220px] flex-1">
                    <label htmlFor="db-cron" className="text-xs font-medium text-ink-secondary">
                      Automatic backup schedule (cron, server time, empty = off)
                    </label>
                    <input
                      id="db-cron"
                      value={cronInput}
                      onChange={(e) => setCronInput(e.target.value)}
                      placeholder="0 3 * * *"
                      list="cron-presets"
                      className="mt-1 min-h-11 w-full rounded-[12px] border border-hairline bg-surface-tile px-3 font-mono text-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
                    />
                    <datalist id="cron-presets">
                      <option value="0 3 * * *">Every day at 03:00</option>
                      <option value="0 */6 * * *">Every 6 hours</option>
                      <option value="0 * * * *">Every hour</option>
                      <option value="0 3 * * 0">Every Sunday at 03:00</option>
                    </datalist>
                  </div>
                  <button
                    type="submit"
                    disabled={savingCron || cronInput.trim() === (selectedDB.backup_cron || '')}
                    className="min-h-11 rounded-[12px] border border-hairline bg-canvas px-4 text-sm font-medium text-ink-primary transition hover:bg-surface-outer disabled:cursor-not-allowed disabled:opacity-60 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
                  >
                    {savingCron ? 'Saving' : 'Save schedule'}
                  </button>
                  {nextRun && <p className="w-full text-xs text-ink-secondary">Next run: {new Date(nextRun).toLocaleString()}</p>}
                </form>
                <button
                  onClick={triggerBackup}
                  disabled={backingUp}
                  className="inline-flex min-h-11 items-center gap-1.5 rounded-[12px] bg-vermilion px-4 text-sm font-semibold text-white transition hover:brightness-110 active:scale-95 disabled:cursor-not-allowed disabled:opacity-60 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
                >
                  <Download className={`h-4 w-4 ${backingUp ? 'animate-bounce' : ''}`} aria-hidden="true" />{' '}
                  {backingUp ? `Backing up (${backupElapsedSec}s)` : 'Back up now'}
                </button>
              </div>

              {backingUp && <BackupProgress elapsedSec={backupElapsedSec} dbName={selectedDB.name} />}

              <div className="rounded-[20px] bg-canvas p-4">
                {backups.length === 0 ? (
                  <p className="text-xs text-ink-secondary">No backup snapshots recorded yet.</p>
                ) : (
                  <div className="space-y-2">
                    {backups.map((b) => (
                      <BackupRow key={b.id} backup={b} onRestore={() => setRestoreTarget(b)} />
                    ))}
                  </div>
                )}
              </div>
            </div>
          ) : (
            <div className="mt-5 space-y-4">
              <div className="rounded-[20px] border border-hairline bg-canvas p-4 text-ink-primary sm:p-5">
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2 text-xs text-ink-secondary">
                  <span>Isolated Read-Only Transaction (5s timeout, max 500 rows)</span>
                  <button
                    onClick={runReadOnlyQuery}
                    className="inline-flex items-center gap-1.5 rounded-[10px] bg-vermilion px-3.5 py-1.5 font-semibold text-white"
                  >
                    <Play className="h-3 w-3" /> Run Query
                  </button>
                </div>
                <textarea
                  value={sqlText}
                  onChange={(e) => setSqlText(e.target.value)}
                  rows={5}
                  className="w-full rounded-[14px] border border-hairline bg-surface-outer p-3.5 font-mono text-xs text-ink-primary focus:outline-2 focus:outline-vermilion"
                />
              </div>

              {sqlResult && (
                <pre className="max-h-[280px] overflow-auto rounded-[20px] border border-hairline bg-canvas p-4 font-mono text-xs text-ink-primary">
                  {sqlResult}
                </pre>
              )}
            </div>
          )}
        </div>
      )}

      {showAdd && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-xs">
          <div className="w-full max-w-md rounded-[28px] border border-hairline bg-canvas p-6 shadow-card-float sm:p-7">
            <div className="flex items-center justify-between">
              <h3 className="text-xl font-semibold">Register Database</h3>
              <button
                onClick={() => setShowAdd(false)}
                className="rounded-[10px] bg-surface-tile px-3 py-1 text-xs font-semibold text-ink-primary hover:bg-hairline"
              >
                Close
              </button>
            </div>
            <form onSubmit={handleCreateDB} className="mt-5 space-y-3">
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Display Name (e.g. Billing Primary)"
                className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
              />
              <select
                value={engine}
                onChange={(e) => setEngine(e.target.value)}
                className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
              >
                <option value="postgres">PostgreSQL</option>
                <option value="mysql">MySQL / MariaDB</option>
                <option value="redis">Redis</option>
                <option value="sqlite">SQLite</option>
              </select>
              <select
                required
                value={nodeId}
                onChange={(e) => setNodeId(e.target.value)}
                className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
              >
                <option value="">Select Host VPS Node</option>
                {nodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name}
                  </option>
                ))}
              </select>
              <select
                value={projectId}
                onChange={(e) => setProjectId(e.target.value)}
                className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
              >
                <option value="">Link to Project (optional)</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
              <input
                required
                value={dbName}
                onChange={(e) => setDbName(e.target.value)}
                placeholder="Database Name / File Path"
                className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-sm"
              />
              <div className="grid grid-cols-2 gap-2">
                <input
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder="Username"
                  className="rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                <input
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="Password"
                  className="rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
              </div>
              {dbErr && (
                <div className="rounded-[12px] border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                  {dbErr}
                </div>
              )}
              <button
                type="submit"
                className="w-full rounded-[14px] bg-vermilion py-3 text-sm font-semibold text-white"
              >
                Save Encrypted Registration
              </button>
            </form>
          </div>
        </div>
      )}

      <ConfirmModal
        open={!!restoreTarget}
        title="Rollback Database Snapshot"
        description={`This overwrites data in "${selectedDB?.db_name}" using backup ${restoreTarget?.file_path}. Nodos first takes a fresh backup of the current data, so you can undo this restore.`}
        confirmWord={selectedDB?.db_name}
        confirmLabel="Confirm Rollback"
        onCancel={() => setRestoreTarget(null)}
        onConfirm={async () => {
          if (selectedDB && restoreTarget) {
            try {
              const res = await apiFetch<{ error?: string }>(`/api/v1/databases/${selectedDB.id}/restore`, {
                method: 'POST',
                body: JSON.stringify({
                  backup_id: restoreTarget.id,
                  confirm_name: selectedDB.db_name,
                }),
              })
              if (res.error) {
                setDbErr(res.error)
              } else {
                setMsg('Restore completed. A safety copy of the previous data is in the backup list.')
              }
            } catch (err: any) {
              setDbErr('Restore failed: ' + (err?.message || 'unknown error'))
            }
            await loadBackups(selectedDB.id).catch(() => {})
          }
          setRestoreTarget(null)
        }}
      />

      <ConfirmModal
        open={!!deleteTarget}
        title="Delete Database Registration"
        description={`Remove "${deleteTarget?.name}" (${deleteTarget?.db_name}) from Nodos monitoring? This does not drop data on your VPS.`}
        confirmWord={deleteTarget?.name}
        confirmLabel="Delete Registration"
        onCancel={() => setDeleteTarget(null)}
        onConfirm={handleDeleteDB}
      />
    </div>
  )
}
