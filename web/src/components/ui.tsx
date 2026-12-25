import { ReactNode, useEffect, useId, useRef, useState } from 'react'
import { AlertTriangle, Check, CheckCircle2, Copy, Info, Loader2, ShieldAlert, X } from 'lucide-react'
import { copyText } from '../lib/api'

// Shared class strings. Focus rings come from index.css, touch targets too.
const btn =
  'inline-flex min-h-11 items-center justify-center gap-2 rounded-[12px] text-sm transition active:scale-[0.98] disabled:cursor-not-allowed disabled:opacity-60'
export const btnPrimary = `${btn} bg-vermilion px-4 font-semibold text-white hover:brightness-90`
export const btnSecondary = `${btn} border border-hairline bg-canvas px-4 font-medium text-ink-primary hover:bg-surface-tile`
export const btnDanger = `${btn} border border-danger-line bg-canvas px-4 font-semibold text-danger hover:bg-danger-soft`
export const btnIcon = `${btn} w-11 shrink-0 border border-hairline bg-canvas text-ink-secondary hover:bg-surface-tile hover:text-ink-primary`
export const inputCls =
  'min-h-11 w-full rounded-[12px] border border-hairline bg-canvas px-3 text-sm text-ink-primary disabled:cursor-not-allowed disabled:bg-surface-tile disabled:opacity-70 aria-[invalid=true]:border-danger'
export const cardCls = 'min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5'
export const pillCls = 'inline-flex items-center gap-1 rounded-full bg-surface-tile px-2.5 py-0.5 text-xs font-medium text-ink-secondary'

export function PageHeader({ title, count, children, actions }: { title: string; count?: number; children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0">
        <h1 className="text-2xl font-medium tracking-tight text-ink-primary sm:text-3xl">
          {title} {count !== undefined && <span className="text-ink-display-muted">({count})</span>}
        </h1>
        <p className="max-w-2xl text-sm text-ink-secondary">{children}</p>
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}

/** A set of choices of which one is active. Wraps on narrow screens so no choice hides behind a scroll. */
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string
  options: readonly { value: T; label: ReactNode }[]
  value: T
  onChange: (v: T) => void
}) {
  return (
    <div role="group" aria-label={label} className="flex max-w-full flex-wrap gap-1 rounded-[16px] bg-surface-tile p-1">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          onClick={() => onChange(o.value)}
          className={`max-w-full rounded-[12px] px-3 text-sm transition ${
            value === o.value ? 'bg-canvas font-semibold text-ink-primary shadow-xs' : 'text-ink-secondary hover:bg-canvas/60 hover:text-ink-primary'
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}

const TONES = {
  ok: { box: 'border-ok/30 bg-ok-soft text-ink-primary', icon: CheckCircle2, ink: 'text-ok' },
  info: { box: 'border-hairline bg-surface-outer text-ink-primary', icon: Info, ink: 'text-ink-secondary' },
  warn: { box: 'border-warn-line bg-warn-soft text-warn-ink', icon: AlertTriangle, ink: 'text-warn-ink' },
  error: { box: 'border-danger-line bg-danger-soft text-danger', icon: ShieldAlert, ink: 'text-danger' },
}
export type Tone = keyof typeof TONES

/** One line of feedback. Pass onClose when the reader should be able to put it away. */
export function Notice({ tone, children, action, onClose }: { tone: Tone; children: ReactNode; action?: ReactNode; onClose?: () => void }) {
  const t = TONES[tone]
  return (
    <div role={tone === 'error' ? 'alert' : 'status'} className={`flex flex-wrap items-center gap-3 rounded-[16px] border px-4 py-2.5 text-sm ${t.box}`}>
      <t.icon className={`h-4 w-4 shrink-0 ${t.ink}`} aria-hidden="true" />
      <div className="min-w-0 flex-1 basis-48 break-words">{children}</div>
      {action}
      {onClose && (
        <button type="button" onClick={onClose} aria-label="Dismiss" className="-my-1.5 inline-flex items-center justify-center rounded-[10px] hover:bg-canvas/60">
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      )}
    </div>
  )
}

export function Spinner({ className = 'h-4 w-4' }: { className?: string }) {
  return <Loader2 className={`${className} animate-spin`} aria-hidden="true" />
}

export function SeverityPill({ severity }: { severity: string }) {
  const map: Record<string, [string, string]> = {
    critical: ['Critical', 'border-danger-line bg-danger-soft text-danger'],
    fail: ['Critical', 'border-danger-line bg-danger-soft text-danger'],
    warning: ['Warning', 'border-warn-line bg-warn-soft text-warn-ink'],
    warn: ['Warning', 'border-warn-line bg-warn-soft text-warn-ink'],
    info: ['Info', 'border-hairline bg-surface-outer text-ink-secondary'],
  }
  const [label, cls] = map[severity] || map.info
  return <span className={`inline-flex shrink-0 items-center rounded-full border px-2.5 py-0.5 text-xs font-semibold ${cls}`}>{label}</span>
}

export function Field({ label, hint, error, children }: { label: ReactNode; hint?: ReactNode; error?: string; children: (id: string) => ReactNode }) {
  const id = useId()
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="mb-1 block text-xs font-medium text-ink-secondary">
        {label}
      </label>
      {children(id)}
      {error ? <p className="mt-1 text-xs text-danger">{error}</p> : hint && <p className="mt-1 text-xs text-ink-secondary">{hint}</p>}
    </div>
  )
}

export function CopyButton({ text, label = 'Copy' }: { text: string; label?: string }) {
  const [state, setState] = useState<'idle' | 'ok' | 'fail'>('idle')
  return (
    <button
      type="button"
      onClick={async () => {
        setState((await copyText(text)) ? 'ok' : 'fail')
        setTimeout(() => setState('idle'), 1800)
      }}
      className={`${btnSecondary} px-3`}
    >
      {state === 'ok' ? <Check className="h-4 w-4 text-ok" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
      <span aria-live="polite">{state === 'ok' ? 'Copied' : state === 'fail' ? 'Select it by hand' : label}</span>
    </button>
  )
}

/** Text from the server where `backticks` mark something to type. */
export function Steps({ text }: { text?: string }) {
  return (text || '').split('`').map((part, i) =>
    i % 2 === 1 ? (
      <code key={i} className="rounded-[6px] border border-hairline bg-canvas px-1 py-0.5 font-mono text-xs text-ink-primary [overflow-wrap:anywhere]">
        {part}
      </code>
    ) : (
      part
    ),
  )
}

export function CodeBlock({ text, label }: { text: string; label?: string }) {
  return (
    <div className="flex flex-wrap items-start gap-2">
      <pre tabIndex={0} aria-label={label} className="min-w-0 flex-1 basis-56 whitespace-pre-wrap break-all rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs text-ink-primary">
        {text}
      </pre>
      <CopyButton text={text} />
    </div>
  )
}

/**
 * A modal built on <dialog>, which traps focus, closes on Escape and hides the page behind it from
 * screen readers. Mark the field to focus first with data-autofocus.
 */
export function Modal({ title, description, onClose, wide, children }: { title: string; description?: ReactNode; onClose: () => void; wide?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (!d.open) d.showModal()
    d.querySelector<HTMLElement>('[data-autofocus]')?.focus()
    const before = document.documentElement.style.overflowY
    document.documentElement.style.overflowY = 'hidden'
    return () => {
      document.documentElement.style.overflowY = before
      d.close()
    }
  }, [])
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClose={() => {
        if (!ref.current?.open) onClose()
      }}
      className={`m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-1.5rem)] overflow-y-auto rounded-[24px] border border-hairline bg-canvas p-5 text-ink-primary shadow-card-float backdrop:bg-black/50 sm:p-7 ${wide ? 'max-w-2xl' : 'max-w-lg'}`}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 id={titleId} className="break-words text-xl font-semibold tracking-tight">
            {title}
          </h2>
          {description && <div className="mt-1 text-sm text-ink-secondary">{description}</div>}
        </div>
        <button type="button" onClick={onClose} aria-label="Close" className={btnIcon}>
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </div>
      <div className="mt-5">{children}</div>
    </dialog>
  )
}
