export function StatusBadge({ status }: { status: string }) {
  const s = (status || '').toLowerCase()
  if (s === 'online' || s === 'connected' || s === 'healthy' || s === 'running' || s === 'succeeded' || s === 'completed' || s === 'resolved') {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald/15 px-2.5 py-1 text-xs font-medium text-[#1b7a46]">
        <span className="h-1.5 w-1.5 rounded-full bg-emerald" />
        {status}
      </span>
    )
  }
  if (s === 'degraded' || s === 'pending' || s === 'acknowledged' || s === 'warning' || s === 'rolled_back') {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full bg-amber px-2.5 py-1 text-xs font-semibold text-ink-primary">
        <span className="h-1.5 w-1.5 rounded-full bg-ink-primary" />
        {status}
      </span>
    )
  }
  return (
    <span className="inline-flex items-center gap-1.5 rounded-full bg-vermilion/15 px-2.5 py-1 text-xs font-semibold text-vermilion">
      <span className="h-1.5 w-1.5 rounded-full bg-vermilion" />
      {status || 'unknown'}
    </span>
  )
}

export interface BarItem {
  label: string
  value: number
}

export function StackedBarChart({ items, height = 150 }: { items: BarItem[]; height?: number }) {
  if (!items || items.length === 0) {
    return (
      <div
        className="flex items-center justify-center text-xs text-ink-secondary"
        style={{ height }}
      >
        No VPS telemetry yet.
      </div>
    )
  }

  return (
    <div className="flex items-end justify-between gap-3 pt-4" style={{ height }}>
      {items.map((it, idx) => {
        const clamped = Math.max(4, Math.min(100, Math.round(it.value)))
        return (
          <div key={idx} className="group flex h-full flex-1 flex-col items-center gap-2">
            <span className="text-xs font-medium text-ink-secondary tabular-nums-ramos">
              {Math.round(it.value)}%
            </span>
            <div className="relative flex w-full max-w-[44px] flex-1 items-end overflow-hidden rounded-[14px] bg-surface-tile">
              <div
                className="w-full rounded-[14px] bg-vermilion transition-all duration-500 group-hover:brightness-110"
                style={{ height: `${clamped}%` }}
              />
            </div>
            <span className="max-w-[64px] truncate text-xs text-ink-micro">{it.label}</span>
          </div>
        )
      })}
    </div>
  )
}

export interface DualBarItem {
  label: string
  primary: number
  secondary: number
}

export function DualCapsuleChart({
  items,
  primaryLabel = 'Memory',
  secondaryLabel = 'Network',
}: {
  items: DualBarItem[]
  primaryLabel?: string
  secondaryLabel?: string
}) {
  if (!items || items.length === 0) {
    return (
      <div className="flex h-[156px] items-center justify-center text-xs text-ink-secondary">
        No resource telemetry yet.
      </div>
    )
  }
  const maxVal = Math.max(10, ...items.flatMap((x) => [x.primary, x.secondary]))

  return (
    <div className="space-y-3">
      <div className="flex items-center gap-4 text-xs text-ink-secondary">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-full bg-violet" />
          {primaryLabel}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-full bg-amber" />
          {secondaryLabel}
        </span>
      </div>
      <div className="flex h-[132px] items-end justify-between gap-2.5">
        {items.map((it, idx) => (
          <div key={idx} className="flex h-full flex-1 flex-col items-center justify-end gap-2">
            <div className="flex h-full w-full items-end justify-center gap-1.5">
              <div
                className="w-3 rounded-full bg-violet transition-all duration-500"
                style={{ height: `${Math.max(8, (it.primary / maxVal) * 100)}%` }}
                title={`${primaryLabel}: ${it.primary.toFixed(1)}%`}
              />
              <div
                className="w-3 rounded-full bg-amber transition-all duration-500"
                style={{ height: `${Math.max(8, (it.secondary / maxVal) * 100)}%` }}
                title={`${secondaryLabel}: ${it.secondary.toFixed(1)}%`}
              />
            </div>
            <span className="text-xs text-ink-micro">{it.label}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

function downsampleSeries(vals: number[], maxPoints: number): number[] {
  if (vals.length <= maxPoints) return vals
  const buckets = maxPoints - 1
  const headCount = vals.length - 1
  const out: number[] = []
  for (let b = 0; b < buckets; b++) {
    const start = Math.floor((b * headCount) / buckets)
    const end = Math.max(start + 1, Math.floor(((b + 1) * headCount) / buckets))
    let sum = 0
    for (let i = start; i < end; i++) {
      sum += vals[i]
    }
    out.push(sum / (end - start))
  }
  out.push(vals[vals.length - 1])
  return out
}

export function LatencyLineChart({
  values,
  badgeText,
  badgeTone = 'ok',
  unit = 'ms',
  maxScale,
  emptyText = 'No API latency samples recorded yet.',
}: {
  values: number[]
  badgeText?: string
  badgeTone?: 'ok' | 'error'
  unit?: string
  maxScale?: number
  emptyText?: string
}) {
  const badge = badgeText ? (
    <span
      className={`rounded-full px-2.5 py-0.5 text-xs font-semibold ${
        badgeTone === 'error'
          ? 'bg-vermilion text-white'
          : 'bg-emerald/15 text-[#146c3e]'
      }`}
    >
      {badgeText}
    </span>
  ) : null

  if (!values || values.length === 0) {
    return (
      <div className="space-y-2">
        {badge && <div className="flex justify-end">{badge}</div>}
        <div className="flex h-[132px] items-center justify-center rounded-[14px] bg-surface-subtle text-xs text-ink-secondary">
          {emptyText}
        </div>
      </div>
    )
  }

  const sampled = downsampleSeries(values, 48)
  const pts = sampled.length === 1 ? [sampled[0], sampled[0]] : sampled
  const showDots = sampled.length <= 12
  const rawMax = Math.max(10, ...pts)
  const yMax = maxScale && maxScale >= rawMax ? maxScale : Math.ceil(rawMax * 1.15)
  const yMid = Math.round(yMax / 2)

  const coords = pts.map((v, i) => {
    const clamped = Math.max(0, Math.min(yMax, v))
    const xPct = (i / (pts.length - 1)) * 100
    const yPct = 96 - (clamped / yMax) * 92
    return { xPct, yPct, v }
  })
  const linePoints = coords.map((c) => `${c.xPct.toFixed(2)},${c.yPct.toFixed(2)}`).join(' ')
  const areaPoints = `0,98 ${linePoints} 100,98`

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between text-xs text-ink-micro">
        <span>{values.length} samples</span>
        {badge}
      </div>
      <div className="flex h-[150px] items-stretch gap-2.5">
        <div className="flex flex-col justify-between py-0.5 text-right font-mono text-xs text-ink-micro tabular-nums-ramos">
          <span>{`${yMax}${unit}`}</span>
          <span>{`${yMid}${unit}`}</span>
          <span>{`0${unit}`}</span>
        </div>
        <div className="relative flex-1">
          <svg
            viewBox="0 0 100 100"
            preserveAspectRatio="none"
            className="h-full w-full overflow-visible"
          >
            {[4, 50, 96].map((yPos) => (
              <line
                key={yPos}
                x1="0"
                x2="100"
                y1={yPos}
                y2={yPos}
                stroke="#D4D4D4"
                strokeWidth="1"
                strokeDasharray="3 3"
                vectorEffect="non-scaling-stroke"
              />
            ))}
            <polygon points={areaPoints} fill="rgba(217, 56, 20, 0.10)" />
            <polyline
              fill="none"
              stroke="#D93814"
              strokeWidth="2.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
              points={linePoints}
            />
          </svg>
          {showDots &&
            coords.map((c, idx) => (
              <span
                key={idx}
                className="pointer-events-none absolute h-2 w-2 -translate-x-1/2 -translate-y-1/2 rounded-full border border-white bg-vermilion"
                style={{ left: `${c.xPct}%`, top: `${c.yPct}%` }}
                title={`${c.v.toFixed(1)}${unit}`}
              />
            ))}
        </div>
      </div>
    </div>
  )
}

export function MultiSegmentBar({
  segments,
}: {
  segments: { label: string; pct: number; color: 'amber' | 'emerald' | 'violet' | 'tile' }[]
}) {
  const colorMap = {
    amber: 'bg-amber',
    emerald: 'bg-emerald',
    violet: 'bg-violet',
    tile: 'bg-surface-tile',
  }
  return (
    <div className="space-y-2.5">
      <div className="flex h-3 w-full overflow-hidden rounded-full bg-surface-tile">
        {segments.map((seg, idx) => (
          <div
            key={idx}
            className={`${colorMap[seg.color]} h-full transition-all duration-500`}
            style={{ width: `${Math.max(2, seg.pct)}%` }}
            title={`${seg.label}: ${seg.pct.toFixed(1)}%`}
          />
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-4 text-xs text-ink-secondary">
        {segments.map((seg, idx) => (
          <span key={idx} className="inline-flex items-center gap-1.5">
            <span className={`h-2 w-2 rounded-full ${colorMap[seg.color]}`} />
            {seg.label} ({seg.pct.toFixed(0)}%)
          </span>
        ))}
      </div>
    </div>
  )
}
