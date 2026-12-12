import { useState } from 'react'
import { X } from 'lucide-react'

interface ConfirmModalProps {
  open: boolean
  title: string
  description: string
  confirmWord?: string
  confirmLabel?: string
  danger?: boolean
  onCancel: () => void
  onConfirm: () => Promise<void> | void
}

export function ConfirmModal({
  open,
  title,
  description,
  confirmWord,
  confirmLabel = 'Confirm action',
  danger = true,
  onCancel,
  onConfirm,
}: ConfirmModalProps) {
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)

  if (!open) return null

  const canConfirm = !confirmWord || typed.trim() === confirmWord

  const handleConfirm = async () => {
    if (!canConfirm || busy) return
    setBusy(true)
    try {
      await onConfirm()
      setTyped('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-xs">
      <div className="w-full max-w-md rounded-[28px] border border-hairline bg-canvas p-7 shadow-card-float">
        <div className="flex items-start justify-between gap-4">
          <h3 className="text-xl font-semibold tracking-tight text-ink-primary">{title}</h3>
          <button
            onClick={() => {
              setTyped('')
              onCancel()
            }}
            className="flex h-9 w-9 items-center justify-center rounded-[12px] bg-surface-tile text-ink-secondary hover:bg-hairline hover:text-ink-primary"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <p className="mt-3 text-sm leading-relaxed text-ink-secondary">{description}</p>

        {confirmWord && (
          <div className="mt-5">
            <label className="block text-xs font-medium text-ink-secondary">
              Type <span className="font-mono font-semibold text-ink-primary">{confirmWord}</span> to confirm
            </label>
            <input
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              placeholder={confirmWord}
              className="mt-2 w-full rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-sm text-ink-primary focus:outline-2 focus:outline-vermilion"
            />
          </div>
        )}

        <div className="mt-6 flex items-center justify-end gap-2.5">
          <button
            onClick={() => {
              setTyped('')
              onCancel()
            }}
            className="rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm font-medium text-ink-primary hover:bg-hairline"
          >
            Cancel
          </button>
          <button
            onClick={handleConfirm}
            disabled={!canConfirm || busy}
            className={`rounded-[14px] px-5 py-2.5 text-sm font-semibold transition disabled:opacity-40 ${
              danger
                ? 'bg-vermilion text-white hover:brightness-110'
                : 'border border-hairline bg-surface-tile text-ink-primary hover:bg-hairline'
            }`}
          >
            {busy ? 'Processing...' : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  )
}
