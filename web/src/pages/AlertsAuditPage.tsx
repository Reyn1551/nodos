import { useEffect, useState } from 'react'
import { Bell, CalendarClock, Shield, Trash2 } from 'lucide-react'
import { AlertRule, AuditLog, Incident, MaintenanceWindow } from '../types'
import { apiFetch, timeAgo } from '../lib/api'
import { StatusBadge } from '../components/Charts'

const fieldCls =
  'mt-1 min-h-11 w-full rounded-[12px] border border-hairline bg-canvas px-3 text-sm text-ink-primary focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion'

export function AlertsAuditPage() {
  const [tab, setTab] = useState<'rules' | 'maintenance' | 'audit'>('rules')
  const [rules, setRules] = useState<AlertRule[]>([])
  const [incidents, setIncidents] = useState<Incident[]>([])
  const [windows, setWindows] = useState<MaintenanceWindow[]>([])
  const [audits, setAudits] = useState<AuditLog[]>([])

  // Rule form
  const [rName, setRName] = useState('')
  const [rMetric, setRMetric] = useState('cpu_pct')
  const [rThreshold, setRThreshold] = useState('85')
  const [rChanType, setRChanType] = useState('default')
  const [rChanTarget, setRChanTarget] = useState('')
  const [metricTypes, setMetricTypes] = useState<Record<string, string>>({ cpu_pct: 'CPU usage percent' })
  const [creating, setCreating] = useState(false)
  const metricKeys = Object.keys(metricTypes).sort()

  // Maintenance form
  const [mName, setMName] = useState('')
  const [mMinutes, setMMinutes] = useState('60')
  const [alertErr, setAlertErr] = useState('')

  const loadAll = async () => {
    const [rRes, iRes, mRes, aRes] = await Promise.all([
      apiFetch<{ items: AlertRule[]; metric_types?: Record<string, string> }>('/api/v1/alerts/rules'),
      apiFetch<{ items: Incident[] }>('/api/v1/incidents?status=all'),
      apiFetch<{ items: MaintenanceWindow[] }>('/api/v1/maintenance'),
      apiFetch<{ items: AuditLog[] }>('/api/v1/audit-logs?limit=80'),
    ])
    setRules(rRes.items || [])
    if (rRes.metric_types && Object.keys(rRes.metric_types).length) setMetricTypes(rRes.metric_types)
    setIncidents(iRes.items || [])
    setWindows(mRes.items || [])
    setAudits(aRes.items || [])
  }

  useEffect(() => {
    loadAll().catch(() => {})
  }, [])

  const createRule = async (e: React.FormEvent) => {
    e.preventDefault()
    setAlertErr('')
    const threshold = parseFloat(rThreshold)
    if (Number.isNaN(threshold)) {
      setAlertErr('Threshold must be a number')
      return
    }
    setCreating(true)
    try {
      const useDefault = rChanType === 'default'
      await apiFetch('/api/v1/alerts/rules', {
        method: 'POST',
        body: JSON.stringify({
          name: rName,
          metric_type: rMetric,
          threshold,
          channel_type: useDefault ? '' : rChanType,
          channel_target: useDefault ? '' : rChanTarget,
        }),
      })
      setRName('')
      setRChanTarget('')
      await loadAll()
    } catch (err: any) {
      setAlertErr(err?.message || 'Failed to create alert rule')
    } finally {
      setCreating(false)
    }
  }

  const toggleRule = async (r: AlertRule) => {
    setAlertErr('')
    try {
      await apiFetch(`/api/v1/alerts/rules/${r.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ enabled: !r.enabled }),
      })
      await loadAll()
    } catch (err: any) {
      setAlertErr(err?.message || 'Failed to update alert rule')
    }
  }

  const createMaint = async (e: React.FormEvent) => {
    e.preventDefault()
    setAlertErr('')
    try {
      await apiFetch('/api/v1/maintenance', {
        method: 'POST',
        body: JSON.stringify({ name: mName, minutes: parseInt(mMinutes, 10) || 60 }),
      })
      setMName('')
      await loadAll()
    } catch (err: any) {
      setAlertErr(err?.message || 'Failed to create maintenance window')
    }
  }

  return (
    <div className="space-y-6">
      {alertErr && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {alertErr}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            Alerts, Maintenance & Audit
          </h1>
          <p className="text-sm text-ink-secondary">
            Configure threshold notifications, mute windows, and inspect the immutable action trail.
          </p>
        </div>

        <div className="flex rounded-full bg-surface-tile p-1 text-xs font-medium">
          {(
            [
              ['rules', 'Alert Rules & Incidents'],
              ['maintenance', 'Maintenance Windows'],
              ['audit', 'Audit Trail'],
            ] as const
          ).map(([k, label]) => (
            <button
              key={k}
              onClick={() => setTab(k)}
              className={`min-h-11 rounded-full px-4 transition ${
                tab === k
                  ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                  : 'text-ink-secondary hover:text-ink-primary'
              }`}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      {tab === 'rules' && (
        <div className="space-y-5">
          <form
            onSubmit={createRule}
            className="grid gap-3 rounded-[24px] border border-hairline bg-surface-outer p-5 md:grid-cols-2 xl:grid-cols-6"
          >
            <div className="xl:col-span-2">
              <label htmlFor="rule-name" className="text-xs font-medium text-ink-secondary">Rule name</label>
              <input
                id="rule-name"
                required
                value={rName}
                onChange={(e) => setRName(e.target.value)}
                placeholder="e.g. Shop disk almost full"
                className={fieldCls}
              />
            </div>
            <div className="xl:col-span-2">
              <label htmlFor="rule-metric" className="text-xs font-medium text-ink-secondary">Watch</label>
              <select id="rule-metric" value={rMetric} onChange={(e) => setRMetric(e.target.value)} className={fieldCls}>
                {metricKeys.map((k) => (
                  <option key={k} value={k}>
                    {k}: {metricTypes[k]}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="rule-threshold" className="text-xs font-medium text-ink-secondary">Threshold</label>
              <input
                id="rule-threshold"
                inputMode="decimal"
                value={rThreshold}
                onChange={(e) => setRThreshold(e.target.value)}
                className={`${fieldCls} font-mono`}
              />
            </div>
            <div>
              <label htmlFor="rule-chan" className="text-xs font-medium text-ink-secondary">Send to</label>
              <select id="rule-chan" value={rChanType} onChange={(e) => setRChanType(e.target.value)} className={fieldCls}>
                <option value="default">Default channel (Settings)</option>
                <option value="discord">Discord webhook</option>
                <option value="slack">Slack webhook</option>
                <option value="telegram">Telegram (token|chat id)</option>
                <option value="webhook">HTTP webhook</option>
              </select>
            </div>
            {rChanType !== 'default' && (
              <div className="md:col-span-2 xl:col-span-4">
                <label htmlFor="rule-target" className="text-xs font-medium text-ink-secondary">
                  {rChanType === 'telegram' ? 'Bot token | chat id' : 'Webhook URL'}
                </label>
                <input
                  id="rule-target"
                  required
                  value={rChanTarget}
                  onChange={(e) => setRChanTarget(e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                  className={`${fieldCls} font-mono`}
                />
              </div>
            )}
            <div className="flex items-end">
              <button
                type="submit"
                disabled={creating}
                className="min-h-11 w-full rounded-[12px] bg-vermilion px-4 text-sm font-semibold text-white transition hover:brightness-110 active:scale-95 disabled:cursor-not-allowed disabled:opacity-60 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-vermilion"
              >
                {creating ? 'Adding' : 'Add rule'}
              </button>
            </div>
          </form>

          <div className="grid gap-5 lg:grid-cols-2">
            <div className="rounded-[24px] border border-hairline bg-canvas p-5">
              <div className="mb-3 flex items-center gap-2 text-sm font-semibold">
                <Bell className="h-4 w-4 text-vermilion" /> Configured Rules
              </div>
              <div className="space-y-2">
                {rules.map((r) => (
                  <div
                    key={r.id}
                    className="flex items-center justify-between rounded-[14px] bg-surface-outer px-4 py-3 text-xs"
                  >
                    <div>
                      <div className="font-semibold">{r.name}</div>
                      <div className="font-mono text-[11px] text-ink-micro">
                        {r.metric_type} &gt;= {r.threshold} ·{' '}
                        {r.uses_default_channel ? 'default channel' : `${r.channel_type} ${r.channel_target_hint || ''}`}
                      </div>
                    </div>
                    <button
                      onClick={() => toggleRule(r)}
                      className={`min-h-11 rounded-full px-3 font-semibold ${
                        r.enabled ? 'bg-emerald/15 text-[#1b7a46]' : 'bg-surface-tile text-ink-micro'
                      }`}
                    >
                      {r.enabled ? 'Enabled' : 'Paused'}
                    </button>
                  </div>
                ))}
              </div>
            </div>

            <div className="rounded-[24px] border border-hairline bg-canvas p-5">
              <h3 className="mb-3 text-sm font-semibold">Incident Timeline</h3>
              <div className="max-h-[320px] space-y-2 overflow-auto">
                {incidents.length === 0 ? (
                  <p className="text-xs text-ink-secondary">No incidents recorded.</p>
                ) : (
                  incidents.map((inc) => (
                    <div key={inc.id} className="rounded-[14px] bg-surface-outer p-3 text-xs">
                      <div className="flex items-center justify-between">
                        <span className="font-semibold">{inc.title}</span>
                        <StatusBadge status={inc.status} />
                      </div>
                      <div className="mt-1 text-ink-micro">
                        {inc.details} · {timeAgo(inc.created_at)}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {tab === 'maintenance' && (
        <div className="space-y-5">
          <form
            onSubmit={createMaint}
            className="flex flex-wrap items-center gap-3 rounded-[24px] border border-hairline bg-surface-outer p-5"
          >
            <CalendarClock className="h-4 w-4 text-vermilion" />
            <input
              required
              value={mName}
              onChange={(e) => setMName(e.target.value)}
              placeholder="Maintenance description (e.g. Postgres minor upgrade)"
              className="flex-1 rounded-[14px] bg-canvas px-4 py-2 text-xs"
            />
            <input
              value={mMinutes}
              onChange={(e) => setMMinutes(e.target.value)}
              placeholder="Minutes"
              className="w-24 rounded-[14px] bg-canvas px-3 py-2 font-mono text-xs"
            />
            <button
              type="submit"
              className="rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110"
            >
              Mute Alerts Now
            </button>
          </form>

          <div className="rounded-[24px] border border-hairline bg-canvas p-5 space-y-2">
            {windows.length === 0 ? (
              <p className="text-xs text-ink-secondary">No maintenance windows scheduled.</p>
            ) : (
              windows.map((w) => (
                <div
                  key={w.id}
                  className="flex items-center justify-between rounded-[14px] bg-surface-outer px-4 py-3 text-xs"
                >
                  <div>
                    <div className="font-semibold">{w.name}</div>
                    <div className="font-mono text-[11px] text-ink-micro">
                      {new Date(w.starts_at).toLocaleString()} → {new Date(w.ends_at).toLocaleString()}
                    </div>
                  </div>
                  <button
                    onClick={async () => {
                      await apiFetch(`/api/v1/maintenance/${w.id}`, { method: 'DELETE' })
                      loadAll()
                    }}
                    className="text-ink-micro hover:text-vermilion"
                  >
                    <Trash2 className="h-4 w-4" />
                  </button>
                </div>
              ))
            )}
          </div>
        </div>
      )}

      {tab === 'audit' && (
        <div className="overflow-x-auto rounded-[24px] border border-hairline bg-canvas p-5">
          <div className="mb-3 flex items-center gap-2 text-sm font-semibold">
            <Shield className="h-4 w-4 text-emerald" /> Immutable Operational Audit Trail
          </div>
          <table className="w-full text-left text-xs">
            <thead className="border-b border-hairline text-ink-micro">
              <tr>
                <th className="py-2">Time</th>
                <th className="py-2">Actor</th>
                <th className="py-2">Action</th>
                <th className="py-2">Resource</th>
                <th className="py-2">Details</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-hairline font-mono">
              {audits.map((a) => (
                <tr key={a.id}>
                  <td className="py-2 text-ink-micro">{timeAgo(a.created_at)}</td>
                  <td className="py-2">{a.user_email}</td>
                  <td className="py-2 font-semibold text-vermilion">{a.action}</td>
                  <td className="py-2">
                    {a.resource_type}:{a.resource_id.slice(0, 14)}
                  </td>
                  <td className="max-w-[320px] truncate py-2 text-ink-secondary">{a.details}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
