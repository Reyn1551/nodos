import { useMemo, useRef, useState } from 'react'
import { UptimeBucket } from '../types'

const GOOD = new Set(['online', 'connected', 'healthy', 'running', 'succeeded', 'completed', 'resolved', 'active'])
const WAIT = new Set(['degraded', 'pending', 'acknowledged', 'warning', 'rolled_back', 'stale', 'restarting', 'activating'])
const QUIET = new Set(['info', 'paused', 'unknown', 'unregistered', 'inactive', 'created', ''])

export function StatusBadge({ status }: { status: string }) {
  const s = (status || '').toLowerCase()
  const [box, dot] = GOOD.has(s)
    ? ['bg-ok-soft text-ok', 'bg-emerald']
    : WAIT.has(s)
      ? ['bg-warn-soft text-warn-ink', 'bg-amber']
      : QUIET.has(s)
        ? ['bg-surface-tile text-ink-secondary', 'bg-ink-micro']
        : ['bg-danger-soft text-danger', 'bg-vermilion']
  return (
    <span className={`inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-1 text-xs font-semibold ${box}`}>
      <span className={`h-1.5 w-1.5 rounded-full ${dot}`} aria-hidden="true" />
      {(status || 'unknown').replace(/_/g, ' ')}
    </span>
  )
}

/** A usage bar with its number. It turns amber at 75% and red at 90%, and says so in words for screen readers. */
export function Meter({ label, pct, detail }: { label: string; pct: number; detail?: string }) {
  const v = Math.max(0, Math.min(100, pct || 0))
  const high = v >= 90 ? 'critical' : v >= 75 ? 'high' : ''
  return (
    <div className="min-w-0 text-xs">
      <div className="flex items-baseline justify-between gap-2 text-ink-secondary">
        <span className="min-w-7 truncate">
          {label}
          {detail && <span className="text-ink-micro"> {detail}</span>}
        </span>
        <span className={`min-w-8 shrink-0 text-right font-mono font-semibold ${high === 'critical' ? 'text-danger' : high ? 'text-warn-ink' : 'text-ink-primary'}`}>
          {v.toFixed(v < 10 ? 1 : 0)}%{high && <span className="sr-only"> {high}</span>}
        </span>
      </div>
      <div className="mt-1 h-2 overflow-hidden rounded-full bg-surface-tile" aria-hidden="true">
        <div className={`h-full rounded-full ${high === 'critical' ? 'bg-vermilion' : high ? 'bg-amber' : 'bg-emerald'}`} style={{ width: `${v}%` }} />
      </div>
    </div>
  )
}

export interface ChartPoint {
  /** Position on the time axis, in ms. */
  t: number
  v: number
  /** Highest value inside this point's interval, when v is an average. */
  peak?: number
}

interface TimeChartProps {
  title: string
  points: ChartPoint[]
  format: (v: number) => string
  /** Fixed top of the scale, such as 100 for a percentage. */
  max?: number
  emptyText?: string
  /** Text for a point's position; the default is its time. */
  xLabel?: (p: ChartPoint, index: number) => string
}

function clock(t: number, spanMs: number): string {
  const d = new Date(t)
  return spanMs > 36 * 3600 * 1000
    ? d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
    : d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
}

/** One line over time, with a crosshair that follows the pointer or the arrow keys. */
export function TimeChart({ title, points, format, max, emptyText = 'No samples yet.', xLabel }: TimeChartProps) {
  const [active, setActive] = useState<number | null>(null)
  const plot = useRef<HTMLDivElement>(null)

  const chart = useMemo(() => {
    if (points.length === 0) return null
    const t0 = points[0].t
    const span = Math.max(1, points[points.length - 1].t - t0)
    const highest = Math.max(...points.map((p) => p.peak ?? p.v))
    const top = max !== undefined ? Math.max(max, highest) : highest > 0 ? highest * 1.15 : 1
    const xy = points.map((p) => ({ x: points.length === 1 ? 50 : ((p.t - t0) / span) * 100, y: 100 - (Math.max(0, p.v) / top) * 100 }))
    // A gap much longer than usual means nothing was recorded, so the line breaks instead of inventing values.
    const steps = points
      .slice(1)
      .map((p, i) => p.t - points[i].t)
      .sort((a, b) => a - b)
    const gap = (steps[Math.floor(steps.length / 2)] || 0) * 4
    const parts: string[][] = [[]]
    xy.forEach((c, i) => {
      if (i > 0 && gap > 0 && points[i].t - points[i - 1].t > gap) parts.push([])
      parts[parts.length - 1].push(`${c.x.toFixed(2)},${c.y.toFixed(2)}`)
    })
    const avg = points.reduce((sum, p) => sum + p.v, 0) / points.length
    return { t0, span, highest, top, xy, parts, avg }
  }, [points, max])

  if (!chart) {
    return (
      <figure>
        <figcaption className="text-sm font-semibold">{title}</figcaption>
        <div className="mt-2 flex h-[148px] items-center justify-center rounded-[14px] bg-surface-outer px-4 text-center text-xs text-ink-secondary">{emptyText}</div>
      </figure>
    )
  }

  const last = points.length - 1
  const i = active === null ? null : Math.min(active, last)
  const label = (idx: number) => (xLabel ? xLabel(points[idx], idx) : clock(points[idx].t, chart.span))

  const pick = (clientX: number) => {
    const box = plot.current?.getBoundingClientRect()
    if (!box) return
    const x = ((clientX - box.left) / box.width) * 100
    let best = 0
    chart.xy.forEach((c, idx) => {
      if (Math.abs(c.x - x) < Math.abs(chart.xy[best].x - x)) best = idx
    })
    setActive(best)
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    const at = i ?? last
    const next = e.key === 'ArrowLeft' ? at - 1 : e.key === 'ArrowRight' ? at + 1 : e.key === 'Home' ? 0 : e.key === 'End' ? last : null
    if (next === null) return
    e.preventDefault()
    setActive(Math.max(0, Math.min(last, next)))
  }

  return (
    <figure className="min-w-0">
      <figcaption className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="text-sm font-semibold">{title}</span>
        <span className="text-xs text-ink-secondary">
          now <span className="font-mono font-semibold text-ink-primary">{format(points[last].v)}</span>, average {format(chart.avg)}, peak {format(chart.highest)}
        </span>
      </figcaption>
      <div className="mt-2 flex h-[128px] gap-2">
        <div className="flex w-[4.75rem] shrink-0 flex-col justify-between whitespace-nowrap text-right font-mono text-xs leading-none text-ink-micro" aria-hidden="true">
          <span>{format(chart.top)}</span>
          <span>{format(chart.top / 2)}</span>
          <span>{format(0)}</span>
        </div>
        <div
          ref={plot}
          tabIndex={0}
          role="slider"
          aria-label={`${title}. Use the arrow keys to read values.`}
          aria-valuemin={0}
          aria-valuemax={last}
          aria-valuenow={i ?? last}
          aria-valuetext={`${label(i ?? last)}: ${format(points[i ?? last].v)}`}
          onPointerMove={(e) => pick(e.clientX)}
          onPointerDown={(e) => pick(e.clientX)}
          onPointerLeave={() => setActive(null)}
          onBlur={() => setActive(null)}
          onKeyDown={onKeyDown}
          className="relative min-w-0 flex-1 touch-pan-y"
        >
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="h-full w-full overflow-visible" aria-hidden="true">
            {[0, 50, 100].map((y) => (
              <line key={y} x1="0" x2="100" y1={y} y2={y} stroke="var(--color-hairline)" strokeWidth="1" vectorEffect="non-scaling-stroke" />
            ))}
            {chart.parts.map((part, k) => (
              <g key={k}>
                {part.length > 1 && (
                  <polygon points={`${part[0].split(',')[0]},100 ${part.join(' ')} ${part[part.length - 1].split(',')[0]},100`} fill="var(--color-vermilion)" fillOpacity="0.1" />
                )}
                <polyline
                  points={part.length > 1 ? part.join(' ') : `${part[0]} ${part[0]}`}
                  fill="none"
                  stroke="var(--color-vermilion)"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  vectorEffect="non-scaling-stroke"
                />
              </g>
            ))}
          </svg>
          {i !== null && (
            <>
              <span className="pointer-events-none absolute inset-y-0 w-px bg-ink-micro" style={{ left: `${chart.xy[i].x}%` }} />
              <span
                className="pointer-events-none absolute h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-canvas bg-vermilion"
                style={{ left: `${chart.xy[i].x}%`, top: `${chart.xy[i].y}%` }}
              />
              <span
                className={`pointer-events-none absolute top-0 z-10 whitespace-nowrap rounded-[10px] border border-hairline bg-canvas px-2.5 py-1.5 text-xs shadow-card-float ${
                  chart.xy[i].x > 50 ? '-translate-x-[calc(100%+8px)]' : 'translate-x-2'
                }`}
                style={{ left: `${chart.xy[i].x}%` }}
              >
                <span className="font-mono font-semibold text-ink-primary">{format(points[i].v)}</span>
                {points[i].peak !== undefined && points[i].peak! > points[i].v * 1.05 && <span className="text-ink-secondary"> (peak {format(points[i].peak!)})</span>}
                <span className="block text-ink-secondary">{label(i)}</span>
              </span>
            </>
          )}
        </div>
      </div>
      <div className="ml-[5.25rem] mt-1.5 flex justify-between text-xs text-ink-micro" aria-hidden="true">
        <span>{label(0)}</span>
        {last > 0 && <span>{label(last)}</span>}
      </div>
    </figure>
  )
}

export function formatPct(v: number): string {
  if (v < 0) return 'no data'
  // Never round a real outage up to a clean 100%.
  if (v < 100 && v > 99.99) return '99.99%'
  return `${v === 100 ? '100' : v.toFixed(v >= 99 ? 2 : 1)}%`
}

export function bucketText(b: UptimeBucket): string {
  if (b.checks === 0) return 'not checked'
  const failed = b.checks - b.ok
  return `${failed === 0 ? `all ${b.checks} checks passed` : `${failed} of ${b.checks} checks failed`}${b.ok > 0 ? `, average ${Math.round(b.avg_ms)} ms` : ''}`
}

/** One bar per period. The failed share is drawn in red from the top, so it reads without color too. */
export function UptimeBars({ buckets, label, tall }: { buckets: UptimeBucket[]; label: string; tall?: boolean }) {
  const [active, setActive] = useState<number | null>(null)
  const bad = buckets.filter((b) => b.checks > b.ok).length
  const when = (b: UptimeBucket) => new Date(b.start).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  const shown = active !== null ? buckets[active] : null
  return (
    <div className="relative min-w-0">
      <div role="img" aria-label={`${label}: ${bad === 0 ? 'no failed checks' : `failed checks in ${bad} of ${buckets.length} periods`}`} className={`flex items-stretch gap-[2px] ${tall ? 'h-12' : 'h-7'}`} onPointerLeave={() => setActive(null)}>
        {buckets.map((b, i) => {
          const failed = b.checks > 0 ? 1 - b.ok / b.checks : 0
          return (
            <span key={b.start} onPointerEnter={() => setActive(i)} className={`flex min-w-0 flex-1 flex-col overflow-hidden rounded-[3px] ${b.checks === 0 ? 'bg-surface-tile' : 'bg-emerald'} ${active === i ? 'brightness-125' : ''}`}>
              {failed > 0 && <span className="w-full border-b-2 border-canvas bg-vermilion" style={{ height: `${Math.max(30, failed * 100)}%` }} />}
            </span>
          )
        })}
      </div>
      {shown && (
        <span
          className={`pointer-events-none absolute bottom-full z-10 mb-1.5 w-max max-w-[240px] rounded-[10px] border border-hairline bg-canvas px-2.5 py-1.5 text-xs shadow-card-float ${active! < buckets.length / 2 ? 'left-0' : 'right-0'}`}
        >
          <span className="font-semibold text-ink-primary">{bucketText(shown)}</span>
          <span className="block text-ink-secondary">from {when(shown)}</span>
        </span>
      )}
    </div>
  )
}

/** Incidents per day, critical stacked on warning. Hover or tap a day for its numbers; the table below has them all. */
export function IncidentBars({ days }: { days: { date: string; critical: number; warning: number }[] }) {
  const [active, setActive] = useState<number | null>(null)
  const top = Math.max(1, ...days.map((d) => d.critical + d.warning))
  const name = (date: string) => new Date(`${date}T12:00:00`).toLocaleDateString(undefined, { weekday: days.length <= 7 ? 'short' : undefined, month: 'short', day: 'numeric' })
  const shown = active === null ? null : days[active]
  const ticks = days.length <= 7 ? [] : [0, Math.floor(days.length / 2), days.length - 1]
  return (
    <figure className="min-w-0">
      <figcaption className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-secondary">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-[3px] bg-vermilion" aria-hidden="true" /> Critical
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-[3px] bg-amber" aria-hidden="true" /> Warning
        </span>
      </figcaption>
      <div className="relative mt-3 flex h-36 gap-2" aria-hidden="true">
        <div className="flex w-8 shrink-0 flex-col justify-between text-right font-mono text-xs leading-none text-ink-micro">
          <span>{top}</span>
          <span>0</span>
        </div>
        <div className="flex min-w-0 flex-1 border-y border-hairline" onPointerLeave={() => setActive(null)}>
          {days.map((d, i) => (
            <div key={d.date} onPointerEnter={() => setActive(i)} onPointerDown={() => setActive(i)} className={`flex h-full min-w-0 flex-1 items-end justify-center px-px ${active === i ? 'bg-surface-tile' : ''}`}>
              {d.critical + d.warning > 0 && (
                <div className="flex w-full max-w-6 flex-col gap-[2px] overflow-hidden rounded-t-[4px]" style={{ height: `${Math.max(3, ((d.critical + d.warning) / top) * 100)}%` }}>
                  {d.critical > 0 && <span className="min-h-[3px] w-full bg-vermilion" style={{ flexGrow: d.critical, flexBasis: 0 }} />}
                  {d.warning > 0 && <span className="min-h-[3px] w-full bg-amber" style={{ flexGrow: d.warning, flexBasis: 0 }} />}
                </div>
              )}
            </div>
          ))}
        </div>
        {shown && (
          <span
            className={`pointer-events-none absolute top-1 z-10 whitespace-nowrap rounded-[10px] border border-hairline bg-canvas px-2.5 py-1.5 text-xs shadow-card-float ${active! < days.length / 2 ? 'right-1' : 'left-11'}`}
          >
            <span className="font-semibold text-ink-primary">{name(shown.date)}</span>
            <span className="block text-ink-secondary">
              {shown.critical} critical, {shown.warning} warning
            </span>
          </span>
        )}
      </div>
      <div className="ml-10 mt-1.5 flex text-xs text-ink-micro" aria-hidden="true">
        {ticks.length > 0 ? (
          <span className="flex w-full justify-between">
            {ticks.map((i) => (
              <span key={i}>{name(days[i].date)}</span>
            ))}
          </span>
        ) : (
          days.map((d) => (
            <span key={d.date} className="min-w-0 flex-1 text-center">
              {new Date(`${d.date}T12:00:00`).toLocaleDateString(undefined, { weekday: 'short' })}
            </span>
          ))
        )}
      </div>
      <details className="mt-3">
        <summary className="flex items-center text-sm font-medium">Show as a table</summary>
        <div className="max-h-80 overflow-auto" tabIndex={0} role="region" aria-label="Incidents per day">
          <table className="w-full max-w-md text-left text-sm">
            <thead className="text-xs text-ink-secondary">
              <tr>
                <th className="py-1.5 pr-3 font-medium">Day</th>
                <th className="py-1.5 pr-3 text-right font-medium">Critical</th>
                <th className="py-1.5 text-right font-medium">Warning</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-hairline tabular-nums">
              {[...days].reverse().map((d) => (
                <tr key={d.date}>
                  <td className="py-1.5 pr-3">{name(d.date)}</td>
                  <td className="py-1.5 pr-3 text-right">{d.critical}</td>
                  <td className="py-1.5 text-right">{d.warning}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  )
}
