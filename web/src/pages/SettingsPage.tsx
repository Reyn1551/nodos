import { useEffect, useState } from 'react'
import { Bell, Check, Loader2, Save, Send } from 'lucide-react'
import { SettingsView } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { btnPrimary, btnSecondary, inputCls, Notice, PageHeader } from '../components/ui'

interface SettingsPageProps {
  onSaved: () => void
}


const CHANNELS: { value: string; label: string; placeholder: string; help: string }[] = [
  {
    value: 'telegram',
    label: 'Telegram',
    placeholder: '123456789:AA...|-1001234567890',
    help: 'Bot token from @BotFather, a | sign, then the chat id (send a message to the bot and open api.telegram.org/bot<token>/getUpdates to find it).',
  },
  { value: 'discord', label: 'Discord', placeholder: 'https://discord.com/api/webhooks/...', help: 'Channel settings > Integrations > Webhooks > Copy URL.' },
  { value: 'slack', label: 'Slack', placeholder: 'https://hooks.slack.com/services/...', help: 'Create an Incoming Webhook for the channel and paste its URL.' },
  { value: 'webhook', label: 'Generic webhook', placeholder: 'https://example.com/nodos-hook', help: 'Nodos POSTs JSON with severity, title, details and text.' },
]

type Status = { kind: 'idle' | 'busy' | 'ok' | 'error'; msg?: string }

export function SettingsPage({ onSaved }: SettingsPageProps) {
  const [view, setView] = useState<SettingsView | null>(null)
  const [loadErr, setLoadErr] = useState('')

  const [chType, setChType] = useState('telegram')
  const [chTarget, setChTarget] = useState('')
  const [chStatus, setChStatus] = useState<Status>({ kind: 'idle' })
  const [testStatus, setTestStatus] = useState<Status>({ kind: 'idle' })

  const [digestEnabled, setDigestEnabled] = useState(true)
  const [digestHour, setDigestHour] = useState('8')
  const [auditHours, setAuditHours] = useState('24')
  const [autoRollback, setAutoRollback] = useState(true)
  const [healthTimeout, setHealthTimeout] = useState('90')
  const [backupKeep, setBackupKeep] = useState('7')
  const [backupTimeout, setBackupTimeout] = useState('30')
  const [notifyLogin, setNotifyLogin] = useState(true)
  const [sessionHours, setSessionHours] = useState('24')
  const [auditDays, setAuditDays] = useState('365')
  const [saveStatus, setSaveStatus] = useState<Status>({ kind: 'idle' })
  const [digestStatus, setDigestStatus] = useState<Status>({ kind: 'idle' })

  const apply = (v: SettingsView) => {
    setView(v)
    if (v.notify.channel_type) setChType(v.notify.channel_type)
    setDigestEnabled(v.digest_enabled)
    setDigestHour(String(v.digest_hour))
    setAuditHours(String(v.audit_interval_hours))
    setAutoRollback(v.deploy_auto_rollback)
    setHealthTimeout(String(v.deploy_health_timeout_sec))
    setBackupKeep(String(v.backup_keep))
    setBackupTimeout(String(v.backup_timeout_min))
    setNotifyLogin(v.notify_new_login)
    setSessionHours(String(v.session_hours))
    setAuditDays(String(v.audit_log_days))
  }

  const load = () =>
    apiFetch<SettingsView>('/api/v1/settings')
      .then((v) => {
        setLoadErr('')
        apply(v)
      })
      .catch((e) => setLoadErr(e.message))

  useEffect(() => {
    void load()
  }, [])

  const channel = CHANNELS.find((c) => c.value === chType) || CHANNELS[0]

  const saveChannel = async (e: React.FormEvent) => {
    e.preventDefault()
    setChStatus({ kind: 'busy' })
    try {
      const v = await apiFetch<SettingsView>('/api/v1/settings', {
        method: 'PUT',
        body: JSON.stringify({ notify: { channel_type: chType, channel_target: chTarget } }),
      })
      apply(v)
      setChTarget('')
      setChStatus({ kind: 'ok', msg: 'Saved. Press Send test to check it arrives.' })
      onSaved()
    } catch (err: any) {
      setChStatus({ kind: 'error', msg: err.message })
    }
  }

  const clearChannel = async () => {
    setChStatus({ kind: 'busy' })
    try {
      const v = await apiFetch<SettingsView>('/api/v1/settings', { method: 'PUT', body: JSON.stringify({ notify: { clear: true } }) })
      apply(v)
      setChStatus({ kind: 'ok', msg: 'Channel removed.' })
      onSaved()
    } catch (err: any) {
      setChStatus({ kind: 'error', msg: err.message })
    }
  }

  const sendTest = async () => {
    setTestStatus({ kind: 'busy' })
    try {
      // With a target typed in, test that one before saving it; otherwise test the saved channel.
      const body = chTarget.trim() ? JSON.stringify({ channel_type: chType, channel_target: chTarget }) : undefined
      await apiFetch('/api/v1/settings/notify-test', { method: 'POST', body })
      setTestStatus({ kind: 'ok', msg: 'Test message sent. Check the channel.' })
    } catch (err: any) {
      setTestStatus({ kind: 'error', msg: err.message })
    }
  }

  const num = (v: string) => (v.trim() === '' ? NaN : Number(v))
  const ranges = {
    digestHour: [0, 23],
    auditHours: [0, 720],
    healthTimeout: [0, 600],
    backupKeep: [1, 365],
    backupTimeout: [1, 360],
    sessionHours: [1, 720],
    auditDays: [0, 3650],
  } as const
  const invalid = (v: string, [min, max]: readonly [number, number]) => {
    const n = num(v)
    return !Number.isInteger(n) || n < min || n > max
  }
  const formInvalid =
    invalid(digestHour, ranges.digestHour) ||
    invalid(auditHours, ranges.auditHours) ||
    invalid(healthTimeout, ranges.healthTimeout) ||
    invalid(backupKeep, ranges.backupKeep) ||
    invalid(backupTimeout, ranges.backupTimeout) ||
    invalid(sessionHours, ranges.sessionHours) ||
    invalid(auditDays, ranges.auditDays)

  const saveAutomation = async (e: React.FormEvent) => {
    e.preventDefault()
    if (formInvalid) {
      setSaveStatus({ kind: 'error', msg: 'Fix the highlighted fields first.' })
      return
    }
    setSaveStatus({ kind: 'busy' })
    try {
      const v = await apiFetch<SettingsView>('/api/v1/settings', {
        method: 'PUT',
        body: JSON.stringify({
          digest_enabled: digestEnabled,
          digest_hour: num(digestHour),
          audit_interval_hours: num(auditHours),
          deploy_auto_rollback: autoRollback,
          deploy_health_timeout_sec: num(healthTimeout),
          backup_keep: num(backupKeep),
          backup_timeout_min: num(backupTimeout),
          notify_new_login: notifyLogin,
          session_hours: num(sessionHours),
          audit_log_days: num(auditDays),
        }),
      })
      apply(v)
      setSaveStatus({ kind: 'ok', msg: 'Saved.' })
      onSaved()
    } catch (err: any) {
      setSaveStatus({ kind: 'error', msg: err.message })
    }
  }

  const sendDigest = async () => {
    setDigestStatus({ kind: 'busy' })
    try {
      await apiFetch('/api/v1/settings/digest-now', { method: 'POST' })
      setDigestStatus({ kind: 'ok', msg: 'Report sent.' })
    } catch (err: any) {
      setDigestStatus({ kind: 'error', msg: err.message })
    }
  }

  if (!view) {
    return (
      <div className="space-y-4">
        <PageHeader title="Settings">Notifications, automatic jobs and sign-in.</PageHeader>
        {loadErr ? (
          <Notice
            tone="error"
            action={
              <button onClick={() => void load()} className={btnSecondary}>
                Try again
              </button>
            }
          >
            Could not load settings: {loadErr}.
          </Notice>
        ) : (
          <p className="flex items-center gap-2 text-sm text-ink-secondary">
            <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> Loading settings
          </p>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <PageHeader title="Settings">
        Notifications, automatic jobs and sign-in. Schedules follow the server clock: {new Date(view.server_time).toLocaleString()} ({view.server_timezone}).
      </PageHeader>

      <section aria-labelledby="notify-h" className="rounded-[24px] border border-hairline bg-surface-outer p-5 sm:p-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 id="notify-h" className="flex items-center gap-2 text-lg font-semibold text-ink-primary">
              <Bell className="h-5 w-5" aria-hidden="true" /> Where should problems go?
            </h2>
            <p className="text-sm text-ink-secondary">Alerts, failed backups, failed or rolled back deploys and the daily report are sent here.</p>
          </div>
          <span
            className={`rounded-full border px-3 py-1 text-xs font-semibold ${
              view.notify.configured ? 'border-hairline bg-ok-soft text-ok' : 'border-warn-line bg-warn-soft text-warn-ink'
            }`}
          >
            {view.notify.configured
              ? `${view.notify.channel_type} ${view.notify.channel_target_hint || ''}${view.notify.source === 'env' ? ' (from env)' : ''}`
              : 'Not set'}
          </span>
        </div>

        <form onSubmit={saveChannel} className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-[200px_1fr]">
          <div>
            <label htmlFor="ch-type" className="text-sm font-medium text-ink-secondary">
              Channel
            </label>
            <select id="ch-type" value={chType} onChange={(e) => setChType(e.target.value)} className={inputCls}>
              {CHANNELS.map((c) => (
                <option key={c.value} value={c.value}>
                  {c.label}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label htmlFor="ch-target" className="text-sm font-medium text-ink-secondary">
              {chType === 'telegram' ? 'Bot token | chat id' : 'Webhook URL'}
            </label>
            <input
              id="ch-target"
              value={chTarget}
              onChange={(e) => setChTarget(e.target.value)}
              placeholder={channel.placeholder}
              autoComplete="off"
              spellCheck={false}
              aria-describedby="ch-help"
              aria-invalid={chStatus.kind === 'error'}
              className={`${inputCls} font-mono`}
            />
            <p id="ch-help" className="mt-1.5 text-xs text-ink-secondary">
              {channel.help} Stored encrypted. The saved value is never shown again.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2 md:col-start-2">
            <button type="submit" disabled={chStatus.kind === 'busy' || !chTarget.trim()} className={btnPrimary}>
              {chStatus.kind === 'busy' ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Save className="h-4 w-4" aria-hidden="true" />}
              Save channel
            </button>
            <button
              type="button"
              onClick={sendTest}
              disabled={testStatus.kind === 'busy' || (!chTarget.trim() && !view.notify.configured)}
              className={btnSecondary}
            >
              {testStatus.kind === 'busy' ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Send className="h-4 w-4" aria-hidden="true" />}
              Send test
            </button>
            {view.notify.source === 'settings' && (
              <button type="button" onClick={clearChannel} disabled={chStatus.kind === 'busy'} className={btnSecondary}>
                Remove
              </button>
            )}
          </div>
          <div className="md:col-start-2">
            <StatusLine status={chStatus} />
            <StatusLine status={testStatus} />
          </div>
        </form>
      </section>

      <form onSubmit={saveAutomation} aria-labelledby="auto-h" className="rounded-[24px] border border-hairline bg-surface-outer p-5 sm:p-6">
        <h2 id="auto-h" className="text-lg font-semibold text-ink-primary">
          Automatic jobs and sign-in
        </h2>
        <div className="mt-4 grid grid-cols-1 gap-x-6 gap-y-8 md:grid-cols-2 xl:grid-cols-4">
          <fieldset className="space-y-3">
            <legend className="text-sm font-semibold text-ink-primary">Daily report</legend>
            <Toggle id="digest-on" checked={digestEnabled} onChange={setDigestEnabled} label="Send a daily summary" />
            <NumField id="digest-hour" label="Hour of day (0-23, server time)" value={digestHour} onChange={setDigestHour} bad={invalid(digestHour, ranges.digestHour)} disabled={!digestEnabled} />
            <p className="text-xs text-ink-secondary">Last sent: {view.digest_last_sent ? timeAgo(view.digest_last_sent) : 'never'}</p>
            <button type="button" onClick={sendDigest} disabled={digestStatus.kind === 'busy' || !view.notify.configured} className={btnSecondary}>
              {digestStatus.kind === 'busy' ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Send className="h-4 w-4" aria-hidden="true" />}
              Send report now
            </button>
            <StatusLine status={digestStatus} />
          </fieldset>

          <fieldset className="space-y-3">
            <legend className="text-sm font-semibold text-ink-primary">Deploys and audits</legend>
            <Toggle id="auto-rb" checked={autoRollback} onChange={setAutoRollback} label="Roll back when the app is unhealthy after a deploy" />
            <NumField id="health-to" label="Health check time limit (seconds, 0 = skip)" value={healthTimeout} onChange={setHealthTimeout} bad={invalid(healthTimeout, ranges.healthTimeout)} />
            <NumField id="audit-h" label="Re-audit projects every (hours, 0 = off)" value={auditHours} onChange={setAuditHours} bad={invalid(auditHours, ranges.auditHours)} />
          </fieldset>

          <fieldset className="space-y-3">
            <legend className="text-sm font-semibold text-ink-primary">Backups</legend>
            <NumField id="bk-keep" label="Copies to keep per database (1-365)" value={backupKeep} onChange={setBackupKeep} bad={invalid(backupKeep, ranges.backupKeep)} />
            <NumField id="bk-to" label="Time limit per backup (minutes, 1-360)" value={backupTimeout} onChange={setBackupTimeout} bad={invalid(backupTimeout, ranges.backupTimeout)} />
            <p className="text-xs text-ink-secondary">Schedules are set per database on the Databases page.</p>
          </fieldset>

          <fieldset className="space-y-3">
            <legend className="text-sm font-semibold text-ink-primary">Sign-in and records</legend>
            <Toggle id="new-login" checked={notifyLogin} onChange={setNotifyLogin} label="Tell me about sign-ins from a new address" />
            <NumField id="sess-h" label="Stay signed in for (hours, 1-720)" value={sessionHours} onChange={setSessionHours} bad={invalid(sessionHours, ranges.sessionHours)} />
            <NumField id="audit-d" label="Keep the audit log for (days, 0 = always)" value={auditDays} onChange={setAuditDays} bad={invalid(auditDays, ranges.auditDays)} />
          </fieldset>
        </div>
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <button type="submit" disabled={saveStatus.kind === 'busy'} className={btnPrimary}>
            {saveStatus.kind === 'busy' ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Save className="h-4 w-4" aria-hidden="true" />}
            Save
          </button>
          <StatusLine status={saveStatus} />
        </div>
      </form>
    </div>
  )
}

function StatusLine({ status }: { status: Status }) {
  if (status.kind === 'ok') {
    return (
      <p role="status" className="flex items-center gap-1.5 text-sm text-ok">
        <Check className="h-4 w-4" aria-hidden="true" /> {status.msg}
      </p>
    )
  }
  if (status.kind === 'error') {
    return (
      <p role="alert" className="break-words text-sm text-danger">
        {status.msg}
      </p>
    )
  }
  return null
}

function NumField(props: { id: string; label: string; value: string; onChange: (v: string) => void; bad: boolean; disabled?: boolean }) {
  return (
    <div>
      <label htmlFor={props.id} className="text-sm text-ink-secondary">
        {props.label}
      </label>
      <input
        id={props.id}
        inputMode="numeric"
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        disabled={props.disabled}
        aria-invalid={props.bad}
        className={inputCls}
      />
      {props.bad && !props.disabled && <p className="mt-1 text-xs text-danger">Out of range</p>}
    </div>
  )
}

function Toggle({ id, checked, onChange, label }: { id: string; checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <label htmlFor={id} className="flex min-h-11 cursor-pointer items-center gap-3 text-sm text-ink-primary">
      <input id={id} type="checkbox" role="switch" checked={checked} onChange={(e) => onChange(e.target.checked)} className="switch" />
      {label}
    </label>
  )
}
