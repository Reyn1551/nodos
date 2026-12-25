import { useCallback, useEffect, useState } from 'react'
import { LogOut, Monitor } from 'lucide-react'
import { apiFetch, timeAgo } from '../lib/api'
import { setTheme, ThemeChoice, useTheme } from '../lib/theme'
import { User, UserSession } from '../types'
import { btnDanger, btnPrimary, btnSecondary, CodeBlock, CopyButton, Field, inputCls, Modal, Notice, pillCls, Segmented, Spinner, Tone } from './ui'

const THEMES: { value: ThemeChoice; label: string }[] = [
  { value: 'auto', label: 'Same as device' },
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
]

export function AccountModal({ user, onClose, onChanged, onLogout }: { user: User; onClose: () => void; onChanged: () => void; onLogout: () => void }) {
  const { choice } = useTheme()
  const [status, setStatus] = useState<{ enabled: boolean; recovery_codes_left: number } | null>(null)
  const [sessions, setSessions] = useState<UserSession[] | null>(null)
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [busy, setBusy] = useState('')
  const [codes, setCodes] = useState<string[]>([])

  const load = useCallback(async () => {
    try {
      const [st, list] = await Promise.all([
        apiFetch<{ enabled: boolean; recovery_codes_left: number }>('/api/v1/auth/totp/status'),
        apiFetch<{ items: UserSession[] }>('/api/v1/auth/sessions'),
      ])
      setStatus(st)
      setSessions(list.items || [])
    } catch (err: any) {
      setMsg({ tone: 'error', text: err.message })
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  /** Runs one account change and reports how it went. Returns whether it worked. */
  const run = async (id: string, okText: string, fn: () => Promise<unknown>) => {
    setBusy(id)
    setMsg(null)
    try {
      await fn()
      setMsg(okText ? { tone: 'ok', text: okText } : null)
      await load()
      onChanged()
      return true
    } catch (err: any) {
      setMsg({ tone: 'error', text: err?.message || 'That did not work' })
      return false
    } finally {
      setBusy('')
    }
  }

  const box = 'rounded-[18px] border border-hairline bg-surface-outer p-4'
  return (
    <Modal wide title="Your account" description={`${user.email}, ${user.role}`} onClose={onClose}>
      <div className="space-y-4">
        {msg && (
          <Notice tone={msg.tone} onClose={() => setMsg(null)}>
            {msg.text}
          </Notice>
        )}

        {codes.length > 0 && (
          <section className="rounded-[18px] border border-warn-line bg-warn-soft p-4" aria-labelledby="codes-h">
            <h3 id="codes-h" className="text-sm font-semibold text-warn-ink">
              Save these recovery codes now
            </h3>
            <p className="mt-1 text-sm text-warn-ink">Each one signs you in once if you lose your phone. They are not shown again.</p>
            <ul className="mt-3 grid grid-cols-2 gap-2 font-mono text-sm text-ink-primary sm:grid-cols-4">
              {codes.map((c) => (
                <li key={c} className="rounded-[10px] bg-canvas px-2 py-1.5 text-center">
                  {c}
                </li>
              ))}
            </ul>
            <div className="mt-3 flex flex-wrap gap-2">
              <CopyButton text={codes.join('\n')} label="Copy all" />
              <button type="button" onClick={() => setCodes([])} className={btnSecondary}>
                I saved them
              </button>
            </div>
          </section>
        )}

        <TwoFactor status={status} busy={busy} run={run} onCodes={setCodes} />

        <PasswordForm busy={busy} run={run} />

        <section className={box} aria-labelledby="sess-h">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 id="sess-h" className="text-sm font-semibold">
              Where you are signed in
            </h3>
            {(sessions?.length || 0) > 1 && (
              <button
                type="button"
                disabled={busy !== ''}
                onClick={() => void run('others', 'All other sessions were signed out.', () => apiFetch('/api/v1/auth/sessions/revoke-others', { method: 'POST' }))}
                className={btnSecondary}
              >
                {busy === 'others' && <Spinner />} Sign out all others
              </button>
            )}
          </div>
          <ul className="mt-3 space-y-2">
            {sessions === null && <li className="text-sm text-ink-secondary">Loading</li>}
            {sessions?.map((s) => (
              <li key={s.id} className="flex flex-wrap items-center gap-3 rounded-[12px] bg-canvas px-3 py-2 text-sm">
                <Monitor className="h-4 w-4 shrink-0 text-ink-secondary" aria-hidden="true" />
                <div className="min-w-0 flex-1 basis-40">
                  <p className="break-words font-medium">
                    {describeBrowser(s.user_agent)} <span className="font-mono text-xs text-ink-secondary">{s.ip_addr}</span>
                  </p>
                  <p className="text-xs text-ink-secondary">
                    Signed in {timeAgo(s.created_at)}, last used {timeAgo(s.last_seen_at)}
                  </p>
                </div>
                {s.current ? (
                  <span className={pillCls}>This one</span>
                ) : (
                  <button
                    type="button"
                    disabled={busy !== ''}
                    onClick={() => void run(s.id, 'That session was signed out.', () => apiFetch(`/api/v1/auth/sessions/${s.id}`, { method: 'DELETE' }))}
                    className={btnDanger}
                  >
                    {busy === s.id && <Spinner />} Sign out
                  </button>
                )}
              </li>
            ))}
          </ul>
        </section>

        <section className={box} aria-labelledby="theme-h">
          <h3 id="theme-h" className="mb-2 text-sm font-semibold">
            Appearance
          </h3>
          <Segmented label="Theme" options={THEMES} value={choice} onChange={setTheme} />
        </section>

        <button type="button" onClick={onLogout} className={`${btnSecondary} w-full`}>
          <LogOut className="h-4 w-4" aria-hidden="true" /> Sign out
        </button>
      </div>
    </Modal>
  )
}

type Run = (id: string, okText: string, fn: () => Promise<unknown>) => Promise<boolean>

function TwoFactor({
  status,
  busy,
  run,
  onCodes,
}: {
  status: { enabled: boolean; recovery_codes_left: number } | null
  busy: string
  run: Run
  onCodes: (codes: string[]) => void
}) {
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string } | null>(null)
  const [code, setCode] = useState('')
  const [form, setForm] = useState<'none' | 'disable' | 'codes'>('none')
  const [password, setPassword] = useState('')

  const post = (path: string, body: object) => apiFetch<{ recovery_codes?: string[] }>(path, { method: 'POST', body: JSON.stringify(body) })
  const reset = () => {
    setForm('none')
    setPassword('')
    setCode('')
  }

  const enable = async (e: React.FormEvent) => {
    e.preventDefault()
    const ok = await run('enable', 'Two-step sign-in is on. Other sessions were signed out.', async () => {
      const res = await post('/api/v1/auth/totp/enable', { otp: code })
      onCodes(res.recovery_codes || [])
    })
    if (ok) {
      setSetup(null)
      reset()
    }
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const ok =
      form === 'disable'
        ? await run('disable', 'Two-step sign-in is off.', () => post('/api/v1/auth/totp/disable', { password, otp: code }))
        : await run('codes', 'New recovery codes created. The old ones no longer work.', async () => {
            const res = await post('/api/v1/auth/totp/recovery-codes', { password })
            onCodes(res.recovery_codes || [])
          })
    if (ok) reset()
  }

  return (
    <section className="rounded-[18px] border border-hairline bg-surface-outer p-4" aria-labelledby="tfa-h">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 flex-1 basis-56">
          <h3 id="tfa-h" className="text-sm font-semibold">
            Two-step sign-in
          </h3>
          <p className="text-sm text-ink-secondary">
            {status === null
              ? 'Loading'
              : status.enabled
                ? `On. ${status.recovery_codes_left} recovery ${status.recovery_codes_left === 1 ? 'code' : 'codes'} left.`
                : 'Off. With it on, a stolen password is not enough to get in.'}
          </p>
        </div>
        {status && !status.enabled && !setup && (
          <button
            type="button"
            disabled={busy !== ''}
            onClick={() => void run('setup', '', async () => setSetup(await apiFetch('/api/v1/auth/totp/setup', { method: 'POST' })))}
            className={btnPrimary}
          >
            {busy === 'setup' && <Spinner />} Turn on
          </button>
        )}
        {status?.enabled && form === 'none' && (
          <div className="flex flex-wrap gap-2">
            <button type="button" onClick={() => setForm('codes')} className={btnSecondary}>
              New recovery codes
            </button>
            <button type="button" onClick={() => setForm('disable')} className={btnDanger}>
              Turn off
            </button>
          </div>
        )}
      </div>

      {setup && !status?.enabled && (
        <form onSubmit={enable} className="mt-3 space-y-3 border-t border-hairline pt-3">
          <p className="text-sm text-ink-secondary">
            Add this key to your authenticator app, or{' '}
            <a href={setup.otpauth_uri} className="font-medium text-accent underline">
              open it on this device
            </a>
            . Then enter the code it shows.
          </p>
          <CodeBlock label="Authenticator key" text={setup.secret} />
          <div className="flex flex-wrap items-end gap-2">
            <div className="min-w-40 flex-1">
              <Field label="6-digit code">
                {(id) => (
                  <input id={id} required inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))} className={`${inputCls} font-mono`} />
                )}
              </Field>
            </div>
            <button type="submit" disabled={busy !== '' || code.length !== 6} className={btnPrimary}>
              {busy === 'enable' && <Spinner />} Check and turn on
            </button>
          </div>
        </form>
      )}

      {form !== 'none' && (
        <form onSubmit={submit} className="mt-3 grid grid-cols-1 gap-3 border-t border-hairline pt-3 sm:grid-cols-2">
          <Field label="Current password">
            {(id) => <input id={id} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className={inputCls} />}
          </Field>
          {form === 'disable' && (
            <Field label="Authenticator or recovery code">
              {(id) => <input id={id} required autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} className={`${inputCls} font-mono`} />}
            </Field>
          )}
          <div className="flex flex-wrap gap-2 sm:col-span-2">
            <button type="submit" disabled={busy !== ''} className={btnPrimary}>
              {busy === form && <Spinner />}
              {form === 'disable' ? 'Turn off two-step sign-in' : 'Create new codes'}
            </button>
            <button type="button" onClick={reset} className={btnSecondary}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </section>
  )
}

function PasswordForm({ busy, run }: { busy: string; run: Run }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const short = next !== '' && next.length < 10

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const ok = await run('password', 'Password changed. Other sessions were signed out.', () =>
      apiFetch('/api/v1/auth/password', { method: 'POST', body: JSON.stringify({ current_password: current, new_password: next }) })
    )
    if (ok) {
      setCurrent('')
      setNext('')
    }
  }

  return (
    <form onSubmit={submit} className="rounded-[18px] border border-hairline bg-surface-outer p-4">
      <h3 className="text-sm font-semibold">Change password</h3>
      <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label="Current password">
          {(id) => <input id={id} type="password" required autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} className={inputCls} />}
        </Field>
        <Field label="New password" hint="At least 10 characters." error={short ? 'At least 10 characters.' : undefined}>
          {(id) => <input id={id} type="password" required minLength={10} autoComplete="new-password" aria-invalid={short} value={next} onChange={(e) => setNext(e.target.value)} className={inputCls} />}
        </Field>
      </div>
      <button type="submit" disabled={busy !== '' || !current || next.length < 10} className={`${btnPrimary} mt-3`}>
        {busy === 'password' && <Spinner />} Change password
      </button>
    </form>
  )
}

function describeBrowser(ua: string): string {
  const browser = /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ''
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Windows/.test(ua) ? 'Windows' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : ''
  if (browser) return os ? `${browser} on ${os}` : browser
  return ua.slice(0, 40) || 'Unknown client'
}
