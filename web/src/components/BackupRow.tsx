import { RotateCcw, ShieldCheck, ShieldAlert, CloudUpload } from 'lucide-react'
import { DBBackup } from '../types'
import { formatBytes, timeAgo } from '../lib/api'
import { StatusBadge } from './Charts'

const TRIGGER_LABEL: Record<string, string> = {
  manual: 'manual',
  scheduled: 'scheduled',
  'pre-restore': 'safety copy before restore',
}

// Progress indicator displayed while an agent is streaming, compressing, and verifying a snapshot.
export function BackupProgress({ elapsedSec, dbName }: { elapsedSec: number; dbName: string }) {
  const stage =
    elapsedSec < 3
      ? 'Connecting to VPS agent...'
      : elapsedSec < 9
      ? 'Streaming & compressing database dump...'
      : 'Verifying gzip & SHA-256 integrity...'
  const pct = elapsedSec < 3 ? 28 : elapsedSec < 9 ? 62 : 86

  return (
    <div
      role="status"
      aria-live="polite"
      className="rounded-[14px] border border-vermilion/25 bg-canvas p-3 text-xs"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium text-ink-primary">
          {stage} <span className="font-mono text-ink-secondary">({dbName})</span>
        </span>
        <span className="shrink-0 font-mono font-semibold text-vermilion">{elapsedSec}s</span>
      </div>
      <div className="mt-2 h-2 w-full overflow-hidden rounded-full bg-surface-tile">
        <div
          className="h-full rounded-full bg-vermilion transition-all duration-500 animate-pulse"
          style={{ width: `${pct}%` }}
        />
      </div>
    </div>
  )
}

// One backup attempt: status, whether the file was read back and checked, off-site copy, and a restore button.
export function BackupRow({ backup: b, onRestore }: { backup: DBBackup; onRestore?: () => void }) {
  const offsiteFailed = b.offsite_status?.startsWith('failed')
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-[12px] bg-canvas px-3 py-2 text-xs">
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <StatusBadge status={b.status} />
          {b.status === 'completed' &&
            (b.verified ? (
              <span className="inline-flex items-center gap-1 text-emerald" title={b.verify_detail}>
                <ShieldCheck className="h-3.5 w-3.5" aria-hidden="true" /> verified
              </span>
            ) : (
              <span className="inline-flex items-center gap-1 text-warn-ink" title="Recorded by an older agent that did not check the file">
                <ShieldAlert className="h-3.5 w-3.5" aria-hidden="true" /> not verified
              </span>
            ))}
          {b.offsite_status && (
            <span className={`inline-flex items-center gap-1 ${offsiteFailed ? 'text-danger' : 'text-ink-secondary'}`} title={b.offsite_status}>
              <CloudUpload className="h-3.5 w-3.5" aria-hidden="true" /> {offsiteFailed ? 'off-site copy failed' : 'off-site copy'}
            </span>
          )}
          {b.trigger_source && <span className="text-ink-micro">{TRIGGER_LABEL[b.trigger_source] || b.trigger_source}</span>}
        </div>
        <div className="mt-0.5 break-all font-mono text-xs text-ink-micro">
          {b.file_path || b.id} · {formatBytes(b.size_bytes)} · {timeAgo(b.created_at)}
        </div>
        {b.error_msg && <div className="mt-0.5 break-words text-danger">{b.error_msg}</div>}
      </div>
      {onRestore && b.status === 'completed' && b.file_path && (
        <button
          type="button"
          onClick={onRestore}
          className="inline-flex min-h-11 shrink-0 items-center gap-1 rounded-[10px] border border-vermilion/30 bg-vermilion/10 px-3 font-semibold text-vermilion transition hover:bg-vermilion hover:text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
        >
          <RotateCcw className="h-4 w-4" aria-hidden="true" /> Restore
        </button>
      )}
    </div>
  )
}
