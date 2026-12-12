import { useEffect, useRef, useState } from 'react'
import { Terminal, Copy, Check, Trash2 } from 'lucide-react'

interface TerminalPanelProps {
  title: string
  subtitle?: string
  output: string
  interactive?: boolean
  loading?: boolean
  promptUser?: string
  promptHost?: string
  onRunCommand?: (cmd: string) => Promise<void>
  onClear?: () => void
}

export function TerminalPanel({
  title,
  subtitle,
  output,
  interactive = false,
  loading = false,
  promptUser = 'root',
  promptHost,
  onRunCommand,
  onClear,
}: TerminalPanelProps) {
  const [cmd, setCmd] = useState('')
  const [history, setHistory] = useState<string[]>([])
  const [histIdx, setHistIdx] = useState(-1)
  const [copied, setCopied] = useState(false)

  const scrollRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)

  const hostLabel = promptHost || subtitle || 'nodos'

  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight
    }
  }, [output, loading])

  const handleCopy = () => {
    navigator.clipboard.writeText(output || '')
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }

  const executeCmd = async () => {
    const trimmed = cmd.trim()
    if (!trimmed || !onRunCommand || loading) return
    setCmd('')
    setHistIdx(-1)
    setHistory((prev) => (prev[prev.length - 1] === trimmed ? prev : [...prev, trimmed]))
    if (trimmed === 'clear' && onClear) {
      onClear()
      return
    }
    await onRunCommand(trimmed)
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      void executeCmd()
    } else if (e.key === 'ArrowUp') {
      if (history.length === 0) return
      e.preventDefault()
      const nextIdx = histIdx === -1 ? history.length - 1 : Math.max(0, histIdx - 1)
      setHistIdx(nextIdx)
      setCmd(history[nextIdx])
    } else if (e.key === 'ArrowDown') {
      if (histIdx === -1) return
      e.preventDefault()
      if (histIdx >= history.length - 1) {
        setHistIdx(-1)
        setCmd('')
      } else {
        const nextIdx = histIdx + 1
        setHistIdx(nextIdx)
        setCmd(history[nextIdx])
      }
    } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'l') {
      e.preventDefault()
      onClear?.()
    } else if (e.ctrlKey && e.key.toLowerCase() === 'c') {
      e.preventDefault()
      setCmd('')
      setHistIdx(-1)
    }
  }

  const focusTerminalInput = () => {
    if (!interactive) return
    if (window.getSelection()?.toString()) return
    inputRef.current?.focus()
  }

  return (
    <div className="overflow-hidden rounded-[20px] border border-hairline bg-surface-outer text-ink-primary">
      <div className="flex items-center justify-between border-b border-hairline bg-surface-outer px-4 py-2.5">
        <div className="flex items-center gap-2.5">
          <Terminal className="h-4 w-4 text-vermilion" />
          <span className="font-mono text-xs font-semibold text-ink-primary">{title}</span>
          {subtitle && (
            <span className="rounded-md border border-hairline bg-canvas px-2 py-0.5 font-mono text-xs text-ink-secondary">
              {subtitle}
            </span>
          )}
        </div>
        <div className="flex items-center gap-1.5">
          {interactive && onClear && (
            <button
              type="button"
              onClick={onClear}
              className="inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 text-xs font-medium text-ink-secondary transition hover:text-ink-primary"
              title="Clear terminal (Ctrl+L)"
            >
              <Trash2 className="h-3.5 w-3.5" />
              <span>Clear</span>
            </button>
          )}
          <button
            type="button"
            onClick={handleCopy}
            className="inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 text-xs font-medium text-ink-secondary transition hover:text-ink-primary"
          >
            {copied ? <Check className="h-3.5 w-3.5 text-emerald" /> : <Copy className="h-3.5 w-3.5" />}
            <span>{copied ? 'Copied' : 'Copy'}</span>
          </button>
        </div>
      </div>

      <div
        ref={scrollRef}
        onClick={focusTerminalInput}
        className={`max-h-[420px] min-h-[260px] overflow-auto bg-canvas p-4 font-mono text-[13px] leading-relaxed text-ink-primary ${
          interactive ? 'cursor-text' : ''
        }`}
      >
        {output ? (
          <pre className="whitespace-pre-wrap break-words font-mono text-[13px] leading-relaxed text-ink-primary">
            {output}
          </pre>
        ) : (
          !interactive && (
            <div className="text-xs text-ink-secondary">
              {loading ? 'Executing command on remote agent...' : 'No output yet.'}
            </div>
          )
        )}

        {interactive && onRunCommand && (
          <div className={`flex items-center gap-1.5 ${output ? 'mt-2' : ''}`}>
            <span className="shrink-0 select-none font-semibold text-emerald">
              {promptUser}@{hostLabel}
            </span>
            <span className="shrink-0 select-none text-ink-micro">:</span>
            <span className="shrink-0 select-none font-semibold text-vermilion">~</span>
            <span className="mr-1 shrink-0 select-none font-semibold text-ink-primary">$</span>
            {loading ? (
              <span className="text-ink-secondary">executing...</span>
            ) : (
              <input
                ref={inputRef}
                value={cmd}
                onChange={(e) => setCmd(e.target.value)}
                onKeyDown={handleKeyDown}
                autoFocus
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                aria-label="Remote shell command prompt"
                placeholder="type command (e.g. df -h, docker ps, free -h)"
                className="min-w-0 flex-1 bg-transparent font-mono text-[13px] text-ink-primary caret-vermilion placeholder:text-ink-micro focus:outline-none"
              />
            )}
          </div>
        )}
      </div>
    </div>
  )
}
