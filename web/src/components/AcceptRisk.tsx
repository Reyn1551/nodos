import { useState } from 'react'
import { Check, RotateCcw } from 'lucide-react'
import { apiFetch } from '../lib/api'
import { btnPrimary, btnSecondary, Field, inputCls, Modal, Notice, Spinner } from './ui'

const PERIODS = [
  { days: 0, label: 'Until I bring it back' },
  { days: 30, label: '30 days' },
  { days: 90, label: '90 days' },
  { days: 365, label: '1 year' },
]

/**
 * Lets an admin say "we know, and it is fine" about a finding. It then stops counting as open and stops
 * alerting, but stays visible with the reason.
 */
export function AcceptRisk({ itemKey, title, accepted, onChanged }: { itemKey: string; title: string; accepted: boolean; onChanged: () => void | Promise<unknown> }) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [days, setDays] = useState(0)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const send = async (path: string, body: object) => {
    setBusy(true)
    setError('')
    try {
      await apiFetch(path, { method: 'POST', body: JSON.stringify(body) })
      await onChanged()
      setOpen(false)
      setReason('')
    } catch (err: any) {
      setError(err?.message || 'Could not save')
    } finally {
      setBusy(false)
    }
  }

  if (accepted) {
    return (
      <span className="flex flex-col items-end gap-1">
        <button type="button" disabled={busy} onClick={() => void send('/api/v1/dismissals/restore', { key: itemKey })} className={btnSecondary}>
          {busy ? <Spinner /> : <RotateCcw className="h-4 w-4" aria-hidden="true" />} Count it again
        </button>
        {error && <span className="text-xs text-danger">{error}</span>}
      </span>
    )
  }

  return (
    <>
      <button type="button" onClick={() => setOpen(true)} className={btnSecondary}>
        <Check className="h-4 w-4" aria-hidden="true" /> Accept risk
      </button>
      {open && (
        <Modal title="Accept this risk" description={title} onClose={() => !busy && setOpen(false)}>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              void send('/api/v1/dismissals', { key: itemKey, reason, days })
            }}
            className="space-y-4"
          >
            <p className="text-sm text-ink-secondary">It stops counting and stops alerting. It stays in the list with your reason, and the decision goes in the audit log.</p>
            <Field label="Why is this fine?">
              {(id) => <input id={id} data-autofocus required maxLength={300} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Only reachable through the office VPN" className={inputCls} />}
            </Field>
            <Field label="For how long?">
              {(id) => (
                <select id={id} value={days} onChange={(e) => setDays(Number(e.target.value))} className={inputCls}>
                  {PERIODS.map((p) => (
                    <option key={p.days} value={p.days}>
                      {p.label}
                    </option>
                  ))}
                </select>
              )}
            </Field>
            {error && <Notice tone="error">{error}</Notice>}
            <div className="flex flex-wrap justify-end gap-2">
              <button type="button" onClick={() => setOpen(false)} disabled={busy} className={btnSecondary}>
                Cancel
              </button>
              <button type="submit" disabled={busy || !reason.trim()} className={btnPrimary}>
                {busy && <Spinner />} Accept risk
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  )
}
