import { useEffect, useRef, useState } from 'react'
import { Terminal, Copy, Check, Trash2, Moon, Sun, ExternalLink } from 'lucide-react'

import { copyText } from '../lib/api'
import { useTheme } from '../lib/theme'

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
  const page = useTheme()
  // Follows the page until a terminal theme is picked.
  const [picked, setPicked] = useState<TermTheme | null>(() => {
    try {
      const saved = localStorage.getItem('nodos_terminal_theme')
      return saved === 'dark' || saved === 'light' ? saved : null
    } catch {
      return null
    }
  })
  const theme: TermTheme = page.dark ? 'dark' : (picked ?? 'light')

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
    const next: TermTheme = theme === 'light' ? 'dark' : 'light'
    setPicked(next)
    try {
      localStorage.setItem('nodos_terminal_theme', next)
    } catch {
      // ignore storage errors
    }
  }

  const handleCopy = async () => {
    if (!(await copyText(output || ''))) return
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
    ? `flex h-full flex-col overflow-hidden ${isDark ? 'bg-term-bar text-term-ink' : 'bg-surface-outer text-ink-primary'}`
    : `overflow-hidden rounded-[20px] border ${
        isDark ? 'border-term-line bg-term-bar text-term-ink' : 'border-hairline bg-surface-outer text-ink-primary'
      }`

  const headerClass = isDark
    ? 'flex flex-wrap items-center justify-between gap-2 border-b border-term-line bg-term-bar px-4 py-2.5'
    : 'flex flex-wrap items-center justify-between gap-2 border-b border-hairline bg-surface-outer px-4 py-2.5'

  const headerBtnClass = isDark
    ? 'inline-flex items-center gap-1 rounded-[10px] border border-term-line bg-term-bg px-2.5 py-1 text-xs font-medium text-term-soft transition hover:text-white'
    : 'inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-2.5 py-1 text-xs font-medium text-ink-secondary transition hover:text-ink-primary'

  const bodySizing = fullHeight ? 'flex-1 p-5' : 'max-h-[420px] min-h-[260px] p-4'
  const bodyColors = isDark ? 'bg-term-bg text-term-ink' : 'bg-canvas text-ink-primary'

  return (
    <div className={shellClass}>
      <div className={headerClass}>
        <div className="flex items-center gap-2.5">
          <Terminal className={`h-4 w-4 ${isDark ? 'text-term-ok' : 'text-accent'}`} />
          <span className={`font-mono text-xs font-semibold ${isDark ? 'text-term-ink' : 'text-ink-primary'}`}>
            {title}
          </span>
          {subtitle && (
            <span
              className={`rounded-md border px-2 py-0.5 font-mono text-xs ${
                isDark
                  ? 'border-term-line bg-term-bg text-term-soft'
                  : 'border-hairline bg-canvas text-ink-secondary'
              }`}
            >
              {subtitle}
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {!page.dark && (
            <button type="button" onClick={toggleTheme} className={headerBtnClass} title={isDark ? 'Use a light terminal' : 'Use a dark terminal'}>
              {isDark ? <Sun className="h-3.5 w-3.5" aria-hidden="true" /> : <Moon className="h-3.5 w-3.5" aria-hidden="true" />}
              <span>{isDark ? 'Light' : 'Dark'}</span>
            </button>
          )}
          {onOpenNewPage && (
            <button
              type="button"
              onClick={onOpenNewPage}
              className={headerBtnClass}
              title="Open full-page terminal in new tab"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              <span>Full page</span>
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
              <Check className={`h-3.5 w-3.5 ${isDark ? 'text-term-ok' : 'text-ok'}`} />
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
              isDark ? 'text-term-ink' : 'text-ink-primary'
            }`}
          >
            {output}
          </pre>
        ) : (
          !interactive && (
            <div className={`text-xs ${isDark ? 'text-term-muted' : 'text-ink-secondary'}`}>
              {loading ? 'Loading' : 'No output yet.'}
            </div>
          )
        )}

        {interactive && onRunCommand && (
          <div className={`flex flex-wrap items-center gap-x-1.5 ${output ? 'mt-2' : ''}`}>
            <span className={`shrink-0 select-none font-semibold ${isDark ? 'text-term-ok' : 'text-ok'}`}>
              {promptUser}@{hostLabel}
            </span>
            <span className={`shrink-0 select-none ${isDark ? 'text-term-muted' : 'text-ink-micro'}`}>:</span>
            <span className={`shrink-0 select-none font-semibold ${isDark ? 'text-term-accent' : 'text-accent'}`}>
              ~
            </span>
            <span className={`mr-1 shrink-0 select-none font-semibold ${isDark ? 'text-term-ink' : 'text-ink-primary'}`}>
              $
            </span>
            {loading ? (
              <span className={isDark ? 'text-term-muted' : 'text-ink-secondary'}>running</span>
            ) : (
              <input
                ref={inputRef}
                value={cmd}
                onChange={(e) => setCmd(e.target.value)}
                onKeyDown={handleKeyDown}
                autoFocus={fullHeight}
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                aria-label="Remote shell command prompt"
                placeholder="type command (e.g. df -h, docker ps, free -h)"
                className={`min-w-0 flex-1 basis-56 bg-transparent font-mono text-[13px] focus:outline-none ${
                  isDark
                    ? 'text-term-ink caret-term-ok placeholder:text-term-muted'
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
