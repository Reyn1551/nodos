import { useCallback, useEffect, useState } from 'react'
import { Eye, EyeOff, Trash2 } from 'lucide-react'
import { Project, SecretEntry } from '../../types'
import { apiFetch, timeAgo } from '../../lib/api'
import { ConfirmModal } from '../ConfirmModal'
import { btnDanger, btnPrimary, btnSecondary, cardCls, CopyButton, Field, inputCls, Notice, Spinner } from '../ui'

const KEY_RE = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/

export function SecretsPanel({ project, canManage }: { project: Project; canManage: boolean }) {
  const [items, setItems] = useState<SecretEntry[] | null>(null)
  const [reveal, setReveal] = useState(false)
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState<SecretEntry | null>(null)

  const load = useCallback(async () => {
    setItems((await apiFetch<{ items: SecretEntry[] | null }>(`/api/v1/projects/${project.id}/secrets${reveal ? '?reveal=1' : ''}`)).items || [])
  }, [project.id, reveal])

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [load])

  // Plain values do not stay on screen when the tab is left open.
  useEffect(() => {
    if (!reveal) return
    const timer = setTimeout(() => setReveal(false), 60000)
    return () => clearTimeout(timer)
  }, [reveal])

  const badKey = key !== '' && !KEY_RE.test(key.trim())
  const exists = (items || []).some((s) => s.key_name === key.trim())

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    if (badKey) return
    setBusy(true)
    setError('')
    try {
      await apiFetch(`/api/v1/projects/${project.id}/secrets`, { method: 'PUT', body: JSON.stringify({ environment: project.environment, key_name: key.trim(), value }) })
      setKey('')
      setValue('')
      await load()
    } catch (err: any) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-4">
      <form onSubmit={save} className={`${cardCls} grid grid-cols-1 items-start gap-3 md:grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)_auto]`}>
        <Field label="Key" error={badKey ? 'Use letters, digits and underscores, not starting with a digit.' : undefined}>
          {(id) => <input id={id} required aria-invalid={badKey} autoComplete="off" spellCheck={false} value={key} onChange={(e) => setKey(e.target.value)} placeholder="DATABASE_URL" className={`${inputCls} font-mono`} />}
        </Field>
        <Field label="Value" hint="Stored encrypted.">
          {(id) => <input id={id} type="password" autoComplete="new-password" value={value} onChange={(e) => setValue(e.target.value)} className={`${inputCls} font-mono`} />}
        </Field>
        <button type="submit" disabled={busy || badKey} className={`${btnPrimary} md:mt-5`}>
          {busy && <Spinner />} {exists ? 'Replace value' : 'Save secret'}
        </button>
      </form>
      {error && <Notice tone="error">{error}</Notice>}

      <section className={cardCls} aria-label="Saved secrets">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-base font-semibold">Saved secrets ({items?.length ?? 0})</h3>
          {(items?.length || 0) > 0 && (
            <button type="button" aria-pressed={reveal} onClick={() => setReveal(!reveal)} className={btnSecondary}>
              {reveal ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
              {reveal ? 'Hide values' : 'Show values'}
            </button>
          )}
        </div>
        {reveal && <p className="mt-1 text-xs text-ink-secondary">Showing values is written to the audit log. They hide again after a minute.</p>}
        {items && items.length === 0 && <p className="mt-1 text-sm text-ink-secondary">No secret is saved for this project.</p>}
        <ul className="mt-1 divide-y divide-hairline">
          {(items || []).map((s) => (
            <li key={s.id} className="flex flex-wrap items-center gap-3 py-2.5">
              <div className="min-w-0 flex-1 basis-56">
                <p className="break-all font-mono text-sm font-semibold">{s.key_name}</p>
                <p className="break-all font-mono text-xs text-ink-secondary">{reveal ? s.plain_value : s.masked_value}</p>
                <p className="text-xs text-ink-secondary">
                  {s.environment}, version {s.version}, changed {timeAgo(s.updated_at)} by {s.updated_by}
                </p>
              </div>
              {reveal && <CopyButton text={s.plain_value || ''} />}
              {canManage && (
                <button type="button" onClick={() => setRemoving(s)} aria-label={`Delete ${s.key_name}`} className={btnDanger}>
                  <Trash2 className="h-4 w-4" aria-hidden="true" /> Delete
                </button>
              )}
            </li>
          ))}
        </ul>
      </section>
      <ConfirmModal
        open={!!removing}
        title={`Delete ${removing?.key_name}`}
        description="The value cannot be brought back. Anything that already copied it keeps working."
        confirmWord={removing?.key_name}
        confirmLabel="Delete secret"
        onCancel={() => setRemoving(null)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/projects/${project.id}/secrets/${removing!.id}`, { method: 'DELETE' })
          setRemoving(null)
          await load()
        }}
      />
    </div>
  )
}
