import { useEffect, useState } from 'react'
import { Database, Play, Plus, Trash2 } from 'lucide-react'
import { DatabaseRecord, Project, VPSNode } from '../types'
import { apiFetch, formatBytes, timeAgo } from '../lib/api'
import { navigate } from '../lib/route'
import { Meter, StatusBadge } from '../components/Charts'
import { ConfirmModal } from '../components/ConfirmModal'
import { DatabaseBackups } from '../components/DatabaseBackups'
import { btnDanger, btnPrimary, btnSecondary, cardCls, Field, inputCls, Modal, Notice, PageHeader, pillCls, Segmented, Spinner, Tone } from '../components/ui'

interface DatabasesPageProps {
  databases: DatabaseRecord[]
  nodes: VPSNode[]
  projects: Project[]
  selected: string
  tab: string
  canManage: boolean
  onRefresh: () => Promise<void>
}

const PRESETS = [
  { value: '', label: 'Off' },
  { value: '0 3 * * *', label: 'Every day at 03:00' },
  { value: '0 */6 * * *', label: 'Every 6 hours' },
  { value: '0 * * * *', label: 'Every hour' },
  { value: '0 3 * * 0', label: 'Every Sunday at 03:00' },
]

export function DatabasesPage({ databases, nodes, projects, selected, tab: rawTab, canManage, onRefresh }: DatabasesPageProps) {
  const tab = rawTab === 'query' ? 'query' : 'backups'
  const [filter, setFilter] = useState('all')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [scanning, setScanning] = useState(false)
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<DatabaseRecord | null>(null)

  const names = new Map(projects.map((p) => [p.id, p.name]))
  const groupOf = (d: DatabaseRecord) => (d.project_id && names.has(d.project_id) ? d.project_id : 'none')
  const count = (key: string) => databases.filter((d) => groupOf(d) === key).length
  const shown = databases.filter((d) => filter === 'all' || groupOf(d) === filter)
  const db = databases.find((d) => d.id === selected) || shown[0]

  const discover = async () => {
    setScanning(true)
    setMsg(null)
    try {
      const res = await apiFetch<{ added_count: number; total_count: number }>('/api/v1/databases/discover', { method: 'POST' })
      await onRefresh()
      setMsg({ tone: 'ok', text: `${res.added_count} added, ${res.total_count} in total.` })
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    } finally {
      setScanning(false)
    }
  }

  const assign = async (projectId: string) => {
    if (!db) return
    setMsg(null)
    try {
      await apiFetch(`/api/v1/databases/${db.id}/project`, { method: 'PATCH', body: JSON.stringify({ project_id: projectId }) })
      await onRefresh()
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Databases"
        count={databases.length}
        actions={
          <>
            <button onClick={discover} disabled={scanning} className={btnSecondary}>
              {scanning ? <Spinner /> : <Database className="h-4 w-4" aria-hidden="true" />} Find databases
            </button>
            <button onClick={() => setAdding(true)} className={btnPrimary}>
              <Plus className="h-4 w-4" aria-hidden="true" /> Add database
            </button>
          </>
        }
      >
        Encrypted backups that are read back and checked, restores you can undo, and read-only SQL.
      </PageHeader>

      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          {msg.text}
        </Notice>
      )}

      {databases.length === 0 && <div className={`${cardCls} text-sm text-ink-secondary`}>No database yet. "Find databases" looks for Postgres, MySQL, MariaDB, Redis and MongoDB containers on your servers.</div>}

      {databases.length > 0 && projects.length > 0 && (
        <Segmented
          label="Project"
          value={filter}
          onChange={setFilter}
          options={[
            { value: 'all', label: `All (${databases.length})` },
            ...projects.filter((p) => count(p.id) > 0).map((p) => ({ value: p.id, label: `${p.name} (${count(p.id)})` })),
            ...(count('none') > 0 ? [{ value: 'none', label: `No project (${count('none')})` }] : []),
          ]}
        />
      )}

      <ul className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {shown.map((d) => {
          const active = d.id === db?.id
          const old = !d.last_backup_at || Date.now() - new Date(d.last_backup_at).getTime() > 36 * 3600 * 1000
          return (
            <li key={d.id}>
              <button
                type="button"
                aria-pressed={active}
                onClick={() => navigate('databases', d.id, tab === 'query' ? 'query' : '')}
                className={`flex h-full w-full flex-col gap-3 rounded-[24px] border bg-canvas p-4 text-left transition sm:p-5 ${active ? 'border-ink-primary shadow-card-float' : 'border-hairline hover:border-ink-micro'}`}
              >
                <span className="flex items-start justify-between gap-2">
                  <span className="min-w-0">
                    <span className="block truncate font-semibold">{d.name}</span>
                    <span className="block truncate font-mono text-xs text-ink-secondary">
                      {d.engine}, {d.db_name} on {d.node_name || d.node_id}
                    </span>
                  </span>
                  <StatusBadge status={d.status} />
                </span>
                {d.max_conns > 0 && <Meter label="Connections" detail={`${d.active_conns} of ${d.max_conns}`} pct={(d.active_conns / d.max_conns) * 100} />}
                <span className="mt-auto flex flex-wrap items-center gap-2 border-t border-hairline pt-2 text-xs text-ink-secondary">
                  <span className={pillCls}>{names.get(d.project_id || '') || 'no project'}</span>
                  <span>{formatBytes(d.size_bytes)}</span>
                  <span className={`ml-auto ${old ? 'font-semibold text-warn-ink' : ''}`}>{d.last_backup_at ? `backed up ${timeAgo(d.last_backup_at)}` : 'never backed up'}</span>
                </span>
              </button>
            </li>
          )
        })}
      </ul>

      {db && (
        <section aria-label={db.name} className="min-w-0 rounded-[24px] border border-hairline bg-surface-outer p-3 sm:p-6">
          <div className="flex flex-wrap items-end justify-between gap-3 px-1">
            <div className="min-w-0 flex-1 basis-72">
              <h2 className="flex flex-wrap items-center gap-2.5 text-xl font-semibold sm:text-2xl">
                <span className="min-w-0 break-words">{db.name}</span> <StatusBadge status={db.status} />
              </h2>
              <p className="mt-1 break-words font-mono text-xs text-ink-secondary">
                {db.engine}, {db.host}
                {db.port > 0 && `:${db.port}`}, {db.db_name}
                {db.cache_hit_ratio > 0 && `, cache hit ${db.cache_hit_ratio.toFixed(1)}%`}
              </p>
            </div>
            <div className="w-full sm:w-56">
              <Field label="Project">
                {(id) => (
                  <select id={id} value={names.has(db.project_id || '') ? db.project_id : ''} onChange={(e) => void assign(e.target.value)} className={inputCls}>
                    <option value="">No project</option>
                    {projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                )}
              </Field>
            </div>
            {canManage && (
              <button onClick={() => setRemoving(db)} className={btnDanger}>
                <Trash2 className="h-4 w-4" aria-hidden="true" /> Remove
              </button>
            )}
          </div>
          <div className="mt-4">
            <Segmented
              label="Database details"
              value={tab}
              onChange={(t) => navigate('databases', db.id, t)}
              options={[
                { value: 'backups', label: 'Backups' },
                { value: 'query', label: 'Read-only SQL' },
              ]}
            />
          </div>
          <div className="mt-4 space-y-4">
            {tab === 'backups' ? (
              <>
                <Schedule key={db.id} db={db} onSaved={onRefresh} />
                <div className={cardCls}>
                  <DatabaseBackups db={db} onChanged={() => void onRefresh()} />
                </div>
              </>
            ) : (
              <Query key={db.id} db={db} />
            )}
          </div>
        </section>
      )}

      {adding && (
        <AddDatabase
          nodes={nodes}
          projects={projects}
          onClose={() => setAdding(false)}
          onAdded={async (name) => {
            setAdding(false)
            await onRefresh()
            setMsg({ tone: 'ok', text: `${name} was added.` })
          }}
        />
      )}
      <ConfirmModal
        open={!!removing}
        title={`Remove ${removing?.name}`}
        description="Nodos stops watching it and stops its automatic backups. The database itself is not touched."
        confirmWord={removing?.name}
        confirmLabel="Remove from Nodos"
        onCancel={() => setRemoving(null)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/databases/${removing!.id}`, { method: 'DELETE' })
          setRemoving(null)
          navigate('databases')
          await onRefresh()
        }}
      />
    </div>
  )
}

function Schedule({ db, onSaved }: { db: DatabaseRecord; onSaved: () => Promise<void> }) {
  const saved = db.backup_cron || ''
  const [cron, setCron] = useState(saved)
  const [custom, setCustom] = useState(!PRESETS.some((p) => p.value === saved))
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)

  useEffect(() => {
    setCron(saved)
    setCustom(!PRESETS.some((p) => p.value === saved))
  }, [saved])

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setMsg(null)
    try {
      const res = await apiFetch<{ next_run?: string }>(`/api/v1/databases/${db.id}/schedule`, { method: 'PATCH', body: JSON.stringify({ backup_cron: cron.trim() }) })
      await onSaved()
      setMsg({ tone: 'ok', text: res.next_run ? `Next backup: ${new Date(res.next_run).toLocaleString()}.` : 'Automatic backups are off.' })
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    } finally {
      setBusy(false)
    }
  }

  return (
    <form onSubmit={save} className={`${cardCls} space-y-3`}>
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1 basis-52 sm:max-w-xs">
          <Field label="Automatic backup (server time)">
            {(id) => (
              <select
                id={id}
                value={custom ? 'custom' : cron}
                onChange={(e) => {
                  setCustom(e.target.value === 'custom')
                  if (e.target.value !== 'custom') setCron(e.target.value)
                }}
                className={inputCls}
              >
                {PRESETS.map((p) => (
                  <option key={p.value} value={p.value}>
                    {p.label}
                  </option>
                ))}
                <option value="custom">Custom (cron)</option>
              </select>
            )}
          </Field>
        </div>
        {custom && (
          <div className="min-w-0 flex-1 basis-40 sm:max-w-56">
            <Field label="Cron expression">{(id) => <input id={id} required value={cron} onChange={(e) => setCron(e.target.value)} placeholder="0 3 * * *" className={`${inputCls} font-mono`} />}</Field>
          </div>
        )}
        <button type="submit" disabled={busy || cron.trim() === saved} className={btnSecondary}>
          {busy && <Spinner />} Save schedule
        </button>
      </div>
      {msg && <Notice tone={msg.tone}>{msg.text}</Notice>}
    </form>
  )
}

function starterQuery(engine: string): string {
  if (engine === 'sqlite') return "SELECT name FROM sqlite_master WHERE type = 'table' LIMIT 20;"
  return "SELECT table_schema, table_name FROM information_schema.tables\nWHERE table_schema NOT IN ('pg_catalog', 'information_schema') LIMIT 20;"
}

function Query({ db }: { db: DatabaseRecord }) {
  const [sql, setSql] = useState(starterQuery(db.engine))
  const [busy, setBusy] = useState(false)
  const [out, setOut] = useState<{ ok: boolean; text: string } | null>(null)

  const run = async () => {
    setBusy(true)
    try {
      const res = await apiFetch<{ stdout?: string; error?: string }>(`/api/v1/databases/${db.id}/query`, { method: 'POST', body: JSON.stringify({ query: sql }) })
      setOut(res.error ? { ok: false, text: res.error } : { ok: true, text: res.stdout?.trim() || 'No rows.' })
    } catch (err: any) {
      setOut({ ok: false, text: err.message })
    } finally {
      setBusy(false)
    }
  }

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        void run()
      }}
      className={`${cardCls} space-y-3`}
    >
      <Field label="SQL" hint="Reads only, stops after 5 seconds, returns at most 500 rows. Ctrl+Enter runs it.">
        {(id) => (
          <textarea
            id={id}
            rows={5}
            spellCheck={false}
            value={sql}
            onChange={(e) => setSql(e.target.value)}
            onKeyDown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && !busy) {
                e.preventDefault()
                void run()
              }
            }}
            className="w-full rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-sm text-ink-primary"
          />
        )}
      </Field>
      <button type="submit" disabled={busy || !sql.trim()} className={btnPrimary}>
        {busy ? <Spinner /> : <Play className="h-4 w-4" aria-hidden="true" />} Run
      </button>
      {out && !out.ok && <Notice tone="error">{out.text}</Notice>}
      {out?.ok && (
        <pre tabIndex={0} aria-label="Query result" className="max-h-96 overflow-auto rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs">
          {out.text}
        </pre>
      )}
    </form>
  )
}

function AddDatabase({ nodes, projects, onClose, onAdded }: { nodes: VPSNode[]; projects: Project[]; onClose: () => void; onAdded: (name: string) => Promise<void> }) {
  const [form, setForm] = useState({ name: '', engine: 'postgres', node_id: nodes[0]?.id || '', project_id: '', db_name: '', username: 'postgres', password: '' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const set = (k: keyof typeof form) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setForm({ ...form, [k]: e.target.value })

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await apiFetch('/api/v1/databases', { method: 'POST', body: JSON.stringify(form) })
      await onAdded(form.name)
    } catch (err: any) {
      setError(err.message)
      setBusy(false)
    }
  }

  return (
    <Modal title="Add a database" onClose={onClose}>
      <form onSubmit={submit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="Name">{(id) => <input id={id} data-autofocus required value={form.name} onChange={set('name')} placeholder="Shop production" className={inputCls} />}</Field>
        <Field label="Engine">
          {(id) => (
            <select id={id} value={form.engine} onChange={set('engine')} className={inputCls}>
              <option value="postgres">PostgreSQL</option>
              <option value="mysql">MySQL or MariaDB</option>
              <option value="redis">Redis</option>
              <option value="sqlite">SQLite</option>
            </select>
          )}
        </Field>
        <Field label="Server">
          {(id) => (
            <select id={id} required value={form.node_id} onChange={set('node_id')} className={inputCls}>
              <option value="">Choose a server</option>
              {nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="Project (optional)">
          {(id) => (
            <select id={id} value={form.project_id} onChange={set('project_id')} className={inputCls}>
              <option value="">No project</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <div className="sm:col-span-2">
          <Field label={form.engine === 'sqlite' ? 'File path on the server' : 'Database name'}>{(id) => <input id={id} required value={form.db_name} onChange={set('db_name')} className={`${inputCls} font-mono`} />}</Field>
        </div>
        {form.engine !== 'sqlite' && (
          <>
            <Field label="User">{(id) => <input id={id} autoComplete="off" value={form.username} onChange={set('username')} className={`${inputCls} font-mono`} />}</Field>
            <Field label="Password" hint="Stored encrypted.">
              {(id) => <input id={id} type="password" autoComplete="new-password" value={form.password} onChange={set('password')} className={`${inputCls} font-mono`} />}
            </Field>
          </>
        )}
        {error && (
          <div className="sm:col-span-2">
            <Notice tone="error">{error}</Notice>
          </div>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2 sm:col-span-2">

          <button type="button" onClick={onClose} className={btnSecondary}>
            Cancel
          </button>
          <button type="submit" disabled={busy} className={btnPrimary}>
            {busy && <Spinner />} Add
          </button>
        </div>
      </form>
    </Modal>
  )
}
