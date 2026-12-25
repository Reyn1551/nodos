import { useState } from 'react'
import { btnPrimary, btnSecondary, Field, inputCls, Modal, Notice, Spinner } from './ui'

interface ConfirmModalProps {
  open: boolean
  title: string
  description: string
  confirmWord?: string
  confirmLabel?: string
  onCancel: () => void
  /** The dialog stays open and shows the message when this throws. */
  onConfirm: () => Promise<void> | void
}

export function ConfirmModal(props: ConfirmModalProps) {
  return props.open ? <OpenConfirm {...props} /> : null
}

function OpenConfirm({ title, description, confirmWord, confirmLabel = 'Confirm', onCancel, onConfirm }: ConfirmModalProps) {
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const canConfirm = !confirmWord || typed.trim() === confirmWord

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!canConfirm || busy) return
    setBusy(true)
    setError('')
    try {
      await onConfirm()
    } catch (err: any) {
      setError(err?.message || 'That did not work')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={title} description={description} onClose={() => !busy && onCancel()}>
      <form onSubmit={submit} className="space-y-4">
        {confirmWord && (
          <Field
            label={
              <>
                Type <span className="font-mono font-semibold text-ink-primary">{confirmWord}</span> to confirm
              </>
            }
          >
            {(id) => (
              <input id={id} data-autofocus autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} className={`${inputCls} font-mono`} />
            )}
          </Field>
        )}
        {error && <Notice tone="error">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" onClick={onCancel} disabled={busy} className={btnSecondary}>
            Cancel
          </button>
          <button type="submit" disabled={!canConfirm || busy} className={btnPrimary}>
            {busy && <Spinner />}
            {busy ? 'Working' : confirmLabel}
          </button>
        </div>
      </form>
    </Modal>
  )
}
