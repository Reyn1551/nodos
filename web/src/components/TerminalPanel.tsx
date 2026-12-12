import { useEffect, useRef, useState } from 'react'
import { Terminal, Copy, Check, Trash2, Moon, Sun, ExternalLink } from 'lucide-react'

type TermTheme = 'light' | 'dark'

interface TerminalPanelProps {
  title: string
  subtitle?: string
  output: string
  interactive?: boolean
  loading?: boolean
  fullHeight?: boolean
  promptUser?: string
  promptHost?: string
  onRunCommand?: (cmd: string) => Promise<void>
  onClear?: () => void
  onOpenNewPage?: () => void
}

export function TerminalPanel({
  title,
  subtitle,
  output,
  interactive = false,
  loading = false,
  fullHeight = false,
  promptUser = 'root',
  promptHost,
  onRunCommand,
  onClear,
  onOpenNewPage,
}: TerminalPanelProps) {
  const [cmd, setCmd] = useState('')
  const [history, setHistory] = useState<string[]>([])
  const [histIdx, setHistIdx] = useState(-1)
  const [copied, setCopied] = useState(false)
  const [theme, setTheme] = useState<TermTheme>(() => {
    try {
      return localStorage.getItem('nodos_terminal_theme') === 'dark' ? 'dark' : 'light'
    } catch {
      return 'light'
    }
  })

  const scrollRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)

  const hostLabel = promptHost || subtitle || 'nodos'
  const isDark = theme === 'dark'

  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight
    }
  }, [output, loading])

  const toggleTheme = () => {
    setTheme((prev) => {
      const next: TermTheme = prev === 'light' ? 'dark' : 'light'
      try {
        localStorage.setItem('nodos_terminal_theme', next)
      } catch {
        // ignore storage errors
      }
      return next
    })
  }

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

  const shellClass = fullHeight
    ? `flex h-full flex-col overflow-hidden ${isDark ? 'bg-[#161b22] text-[#e6edf3]' : 'bg-surface-outer text-ink-primary'}`
    : `overflow-hidden rounded-[20px] border ${
        isDark ? 'border-[#30363d] bg-[#161b22] text-[#e6edf3]' : 'border-hairline bg-surface-outer text-ink-primary'
      }`

  const headerClass = isDark
    ? 'flex flex-wrap items-center justify-between gap-2 border-b border-[#30363d] bg-[#161b22] px-4 py-2.5'
    : 'flex flex-wrap items-center justify-between gap-2 border-b border-hairline bg-surface-outer px-4 py-2.5'

  const headerBtnClass = isDark
    ? 'inline-flex items-center gap-1 rounded-[10px] border border-[#30363d] bg-[#0f1117] px-2.5 py-1 text-xs font-medium text-[#c9d1d9] transition hover:text-white'
    : 'inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 text-xs font-medium text-ink-secondary transition hover:text-ink-primary'

  const bodySizing = fullHeight ? 'flex-1 p-5' : 'max-h-[420px] min-h-[260px] p-4'
  const bodyColors = isDark ? 'bg-[#0f1117] text-[#e6edf3]' : 'bg-canvas text-ink-primary'

  return (
    <div className={shellClass}>
      <div className={headerClass}>
        <div className="flex items-center gap-2.5">
          <Terminal className={`h-4 w-4 ${isDark ? 'text-[#3fb950]' : 'text-vermilion'}`} />
          <span className={`font-mono text-xs font-semibold ${isDark ? 'text-[#e6edf3]' : 'text-ink-primary'}`}>
            {title}
          </span>
          {subtitle && (
            <span
              className={`rounded-md border px-2 py-0.5 font-mono text-xs ${
                isDark
                  ? 'border-[#30363d] bg-[#0f1117] text-[#c9d1d9]'
                  : 'border-hairline bg-canvas text-ink-secondary'
              }`}
            >
              {subtitle}
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={toggleTheme}
            className={headerBtnClass}
            title={isDark ? 'Switch to light theme' : 'Switch to Linux dark theme'}
          >
            {isDark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
            <span>{isDark ? 'Light' : 'Linux Dark'}</span>
          </button>
          {onOpenNewPage && (
            <button
              type="button"
              onClick={onOpenNewPage}
              className={headerBtnClass}
              title="Open full-page terminal in new tab"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              <span>Full Page</span>
            </button>
          )}
          {interactive && onClear && (
            <button
              type="button"
              onClick={onClear}
              className={headerBtnClass}
              title="Clear terminal (Ctrl+L)"
            >
              <Trash2 className="h-3.5 w-3.5" />
              <span>Clear</span>
            </button>
          )}
          <button type="button" onClick={handleCopy} className={headerBtnClass}>
            {copied ? (
              <Check className={`h-3.5 w-3.5 ${isDark ? 'text-[#3fb950]' : 'text-emerald'}`} />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            <span>{copied ? 'Copied' : 'Copy'}</span>
          </button>
        </div>
      </div>

      <div
        ref={scrollRef}
        onClick={focusTerminalInput}
        className={`overflow-auto font-mono text-[13px] leading-relaxed ${bodySizing} ${bodyColors} ${
          interactive ? 'cursor-text' : ''
        }`}
      >
        {output ? (
          <pre
            className={`whitespace-pre-wrap break-words font-mono text-[13px] leading-relaxed ${
              isDark ? 'text-[#e6edf3]' : 'text-ink-primary'
            }`}
          >
            {output}
          </pre>
        ) : (
          !interactive && (
            <div className={`text-xs ${isDark ? 'text-[#8b949e]' : 'text-ink-secondary'}`}>
              {loading ? 'Executing command on remote agent...' : 'No output yet.'}
            </div>
          )
        )}

        {interactive && onRunCommand && (
          <div className={`flex items-center gap-1.5 ${output ? 'mt-2' : ''}`}>
            <span className={`shrink-0 select-none font-semibold ${isDark ? 'text-[#3fb950]' : 'text-emerald'}`}>
              {promptUser}@{hostLabel}
            </span>
            <span className={`shrink-0 select-none ${isDark ? 'text-[#8b949e]' : 'text-ink-micro'}`}>:</span>
            <span className={`shrink-0 select-none font-semibold ${isDark ? 'text-[#ff7b72]' : 'text-vermilion'}`}>
              ~
            </span>
            <span className={`mr-1 shrink-0 select-none font-semibold ${isDark ? 'text-[#e6edf3]' : 'text-ink-primary'}`}>
              $
            </span>
            {loading ? (
              <span className={isDark ? 'text-[#8b949e]' : 'text-ink-secondary'}>executing...</span>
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
                className={`min-w-0 flex-1 bg-transparent font-mono text-[13px] focus:outline-none ${
                  isDark
                    ? 'text-[#e6edf3] caret-[#3fb950] placeholder:text-[#8b949e]'
                    : 'text-ink-primary caret-vermilion placeholder:text-ink-micro'
                }`}
              />
            )}
          </div>
        )}
      </div>
    </div>
  )
}
