import { useCallback, useEffect, useState } from 'react'
import { Activity, Download } from 'lucide-react'
import { DatabaseRecord, DBBackup } from '../types'
import { apiFetch, formatBytes } from '../lib/api'
import { BackupProgress, BackupRow } from './BackupRow'
import { ConfirmModal } from './ConfirmModal'
import { btnPrimary, btnSecondary, Notice, Spinner, Tone } from './ui'

/** Check, back up and restore one database. Used on the Databases page and inside a project. */
export function DatabaseBackups({ db, onChanged }: { db: DatabaseRecord; onChanged: () => void }) {
  const [backups, setBackups] = useState<DBBackup[] | null>(null)
  const [busy, setBusy] = useState<'' | 'health' | 'backup'>('')
  const [elapsed, setElapsed] = useState(0)
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [restore, setRestore] = useState<DBBackup | null>(null)

  const load = useCallback(async () => {
    const res = await apiFetch<{ items: DBBackup[] | null }>(`/api/v1/databases/${db.id}/backups`)
    return res.items || []
  }, [db.id])

  useEffect(() => {
    let active = true
    setBackups(null)
    setMsg(null)
    load()
      .then((items) => active && setBackups(items))
      .catch((err) => active && setMsg({ tone: 'error', text: err.message }))
    return () => {
      active = false
    }
  }, [load])

  useEffect(() => {
    if (busy !== 'backup') return
    setElapsed(0)
    const timer = window.setInterval(() => setElapsed((s) => s + 1), 1000)
    return () => window.clearInterval(timer)
  }, [busy])

  const run = async (kind: 'health' | 'backup', fn: () => Promise<{ tone: Tone; text: string }>) => {
    setBusy(kind)
    setMsg(null)
    try {
      setMsg(await fn())
    } catch (err: any) {
      setMsg({ tone: 'error', text: err?.message || 'That did not work' })
    } finally {
      setBusy('')
      setBackups(await load().catch(() => backups))
      onChanged()
    }
  }

  const check = () =>
    run('health', async () => {
      const res = await apiFetch<{ database: DatabaseRecord; health?: { detail?: string } }>(`/api/v1/databases/${db.id}/health`, { method: 'POST' })
      const good = res.database.status === 'connected' || res.database.status === 'healthy'
      return { tone: good ? 'ok' : 'warn', text: res.health?.detail || `Status: ${res.database.status}` }
    })

  const backUp = () =>
    run('backup', async () => {
      const { backup: b } = await apiFetch<{ backup?: DBBackup }>(`/api/v1/databases/${db.id}/backups`, { method: 'POST' })
      if (b?.status === 'failed') return { tone: 'error', text: b.error_msg || 'The backup failed.' }
      return { tone: 'ok', text: `Backup made${b?.verified ? ' and read back without errors' : ''}${b?.size_bytes ? `, ${formatBytes(b.size_bytes)}` : ''}.` }
    })

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-2">
        <button type="button" onClick={backUp} disabled={busy !== ''} className={btnPrimary}>
          {busy === 'backup' ? <Spinner /> : <Download className="h-4 w-4" aria-hidden="true" />}
          {busy === 'backup' ? `Backing up (${elapsed}s)` : 'Back up now'}
        </button>
        <button type="button" onClick={check} disabled={busy !== ''} className={btnSecondary}>
          {busy === 'health' ? <Spinner /> : <Activity className="h-4 w-4" aria-hidden="true" />} Check connection
        </button>
      </div>
      {busy === 'backup' && <BackupProgress elapsedSec={elapsed} dbName={db.name} />}
      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          {msg.text}
        </Notice>
      )}
      {backups === null ? (
        !msg && (
          <p className="flex items-center gap-2 text-sm text-ink-secondary">
            <Spinner /> Loading backups
          </p>
        )
      ) : backups.length === 0 ? (
        <p className="text-sm text-ink-secondary">No backup yet.</p>
      ) : (
        <div className="space-y-2">
          {backups.map((b) => (
            <BackupRow key={b.id} backup={b} onRestore={() => setRestore(b)} />
          ))}
        </div>
      )}
      <ConfirmModal
        open={!!restore}
        title={`Restore ${db.name}`}
        description={`This replaces everything in "${db.db_name}" with the backup from ${restore ? new Date(restore.created_at).toLocaleString() : ''}. Nodos backs up the current data first, so you can go back.`}
        confirmWord={db.db_name}
        confirmLabel="Restore"
        onCancel={() => setRestore(null)}
        onConfirm={async () => {
          const res = await apiFetch<{ error?: string }>(`/api/v1/databases/${db.id}/restore`, {
            method: 'POST',
            body: JSON.stringify({ backup_id: restore!.id, confirm_name: db.db_name }),
          })
          if (res.error) throw new Error(res.error)
          setRestore(null)
          setMsg({ tone: 'ok', text: 'Restored. The data from before is the newest backup in this list.' })
          setBackups(await load().catch(() => backups))
          onChanged()
        }}
      />
    </div>
  )
}
