import { useEffect, useState } from 'react'
import { Database, Download, RotateCcw, Play, Plus } from 'lucide-react'
import { DBBackup, DatabaseRecord, Project, VPSNode } from '../types'
import { apiFetch, formatBytes, timeAgo } from '../lib/api'
import { MultiSegmentBar, StatusBadge } from '../components/Charts'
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
  const [backups, setBackups] = useState<DBBackup[]>([])
  const [tab, setTab] = useState<'backups' | 'query'>('backups')
  const [sqlText, setSqlText] = useState('SELECT table_name FROM information_schema.tables LIMIT 20;')
  const [sqlResult, setSqlResult] = useState('')
  const [restoreTarget, setRestoreTarget] = useState<DBBackup | null>(null)
  const [msg, setMsg] = useState('')
  const [dbErr, setDbErr] = useState('')

  // Add DB Modal
  const [showAdd, setShowAdd] = useState(false)
  const [name, setName] = useState('')
  const [engine, setEngine] = useState('postgres')
  const [nodeId, setNodeId] = useState(nodes[0]?.id || '')
  const [projectId, setProjectId] = useState('')
  const [dbName, setDbName] = useState('')
  const [username, setUsername] = useState('postgres')
  const [password, setPassword] = useState('')

  useEffect(() => {
    if (!selectedId && databases.length > 0) setSelectedId(databases[0].id)
  }, [databases, selectedId])

  const selectedDB = databases.find((d) => d.id === selectedId) || null

  const loadBackups = async (id: string) => {
    if (!id) return
    const res = await apiFetch<{ items: DBBackup[] }>(`/api/v1/databases/${id}/backups`)
    setBackups(res.items || [])
  }

  useEffect(() => {
    if (selectedId) loadBackups(selectedId).catch(() => {})
  }, [selectedId])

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
    setMsg('')
    try {
      await apiFetch(`/api/v1/databases/${selectedDB.id}/backups`, { method: 'POST' })
      setMsg('Encrypted backup created and verified.')
      await loadBackups(selectedDB.id)
      onRefresh()
    } catch (err: any) {
      setMsg('Backup error: ' + err.message)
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

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            Database Center <span className="text-ink-display-muted">({databases.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Automated encrypted backups, verified snapshot restore, and isolated read-only SQL inspection.
          </p>
        </div>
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

      <div className="grid gap-4 md:grid-cols-3">
        {databases.length === 0 ? (
          <div className="col-span-full rounded-[24px] border border-hairline bg-surface-outer p-8 text-center text-sm text-ink-secondary">
            No databases registered yet. Register a PostgreSQL, MySQL, Redis, or SQLite database to manage backups and queries.
          </div>
        ) : (
          databases.map((db) => (
            <div
              key={db.id}
              onClick={() => setSelectedId(db.id)}
              className={`cursor-pointer rounded-[24px] border p-5 transition ${
                selectedId === db.id
                  ? 'border-dark-base bg-canvas shadow-card-float'
                  : 'border-hairline bg-canvas hover:border-ink-micro'
              }`}
            >
              <div className="flex items-start justify-between">
                <div>
                  <div className="flex items-center gap-2">
                    <Database className="h-4 w-4 text-vermilion" />
                    <span className="text-base font-semibold">{db.name}</span>
                  </div>
                  <div className="mt-1 font-mono text-xs text-ink-micro">
                    {db.engine} · {db.db_name} ({db.node_name || db.node_id})
                  </div>
                </div>
                <StatusBadge status={db.status} />
              </div>

              <div className="mt-4">
                <MultiSegmentBar
                  segments={[
                    { label: 'Table Data', pct: 58, color: 'amber' },
                    { label: 'Indexes', pct: 26, color: 'emerald' },
                    { label: 'WAL / Free', pct: 16, color: 'violet' },
                  ]}
                />
              </div>

              <div className="mt-3 flex justify-between border-t border-hairline pt-3 text-xs text-ink-micro">
                <span>Size: {formatBytes(db.size_bytes)}</span>
                <span>Backup: {timeAgo(db.last_backup_at)}</span>
              </div>
            </div>
          ))
        )}
      </div>

      {selectedDB && (
        <div className="rounded-[32px] border border-hairline bg-surface-outer p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div>
              <h2 className="text-xl font-semibold">{selectedDB.name}</h2>
              <p className="font-mono text-xs text-ink-secondary">
                {selectedDB.engine}://{selectedDB.host}:{selectedDB.port}/{selectedDB.db_name} · Cron: {selectedDB.backup_cron}
              </p>
            </div>
            <div className="flex items-center gap-2">
              <div className="flex rounded-full bg-surface-tile p-1 text-xs font-medium">
                <button
                  onClick={() => setTab('backups')}
                  className={`rounded-full px-3.5 py-1.5 ${
                    tab === 'backups'
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary'
                  }`}
                >
                  Backups & Restore
                </button>
                <button
                  onClick={() => setTab('query')}
                  className={`rounded-full px-3.5 py-1.5 ${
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

          {msg && (
            <div className="mt-4 rounded-[14px] bg-canvas px-4 py-2.5 text-xs font-medium text-ink-primary">
              {msg}
            </div>
          )}

          {tab === 'backups' ? (
            <div className="mt-5 space-y-4">
              <div className="flex justify-end">
                <button
                  onClick={triggerBackup}
                  className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110"
                >
                  <Download className="h-3.5 w-3.5" /> Run Encrypted Backup Now
                </button>
              </div>

              <div className="rounded-[20px] bg-canvas p-4">
                {backups.length === 0 ? (
                  <p className="text-xs text-ink-secondary">No backup snapshots recorded yet.</p>
                ) : (
                  <div className="space-y-2">
                    {backups.map((b) => (
                      <div
                        key={b.id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-4 py-3 text-xs"
                      >
                        <div>
                          <div className="flex items-center gap-2">
                            <StatusBadge status={b.status} />
                            <span className="font-mono font-medium">{b.file_path || b.id}</span>
                          </div>
                          <div className="mt-1 font-mono text-[11px] text-ink-micro">
                            SHA-256: {b.checksum_sha256 || 'pending'} · {timeAgo(b.created_at)}
                          </div>
                        </div>
                        <button
                          onClick={() => setRestoreTarget(b)}
                          className="inline-flex items-center gap-1 rounded-[10px] bg-canvas px-3 py-1.5 font-semibold text-vermilion hover:bg-vermilion hover:text-white"
                        >
                          <RotateCcw className="h-3 w-3" /> Restore
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          ) : (
            <div className="mt-5 space-y-4">
              <div className="rounded-[20px] border border-hairline bg-canvas p-5 text-ink-primary">
                <div className="mb-2 flex items-center justify-between text-xs text-ink-secondary">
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
          <div className="w-full max-w-md rounded-[28px] border border-hairline bg-canvas p-7 shadow-card-float">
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
        title="Restore Database Snapshot"
        description={`This overwrites data in "${selectedDB?.db_name}" using backup ${restoreTarget?.file_path}.`}
        confirmWord={selectedDB?.db_name}
        confirmLabel="Confirm Restore"
        onCancel={() => setRestoreTarget(null)}
        onConfirm={async () => {
          if (selectedDB && restoreTarget) {
            try {
              await apiFetch(`/api/v1/databases/${selectedDB.id}/restore`, {
                method: 'POST',
                body: JSON.stringify({
                  backup_path: restoreTarget.file_path,
                  confirm_name: selectedDB.db_name,
                }),
              })
              setMsg('Restore command dispatched.')
            } catch (err: any) {
              setMsg('Restore error: ' + (err?.message || 'Failed to restore snapshot'))
            }
          }
          setRestoreTarget(null)
        }}
      />
    </div>
  )
}
