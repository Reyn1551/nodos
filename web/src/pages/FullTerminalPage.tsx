import { useEffect, useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import { VPSNode } from '../types'
import { apiFetch } from '../lib/api'
import { NodosLogo } from '../components/NodosLogo'
import { StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'

interface FullTerminalPageProps {
  nodeId: string
  onExit: () => void
}

export function FullTerminalPage({ nodeId, onExit }: FullTerminalPageProps) {
  const [node, setNode] = useState<VPSNode | null>(null)
  const [connected, setConnected] = useState(false)
  const [output, setOutput] = useState('')
  const [busy, setBusy] = useState(false)
  const [loadErr, setLoadErr] = useState('')

  useEffect(() => {
    let active = true
    const load = async () => {
      try {
        const res = await apiFetch<{ node: VPSNode; connected: boolean }>(`/api/v1/nodes/${nodeId}`)
        if (!active) return
        setNode(res.node)
        setConnected(res.connected)
        setLoadErr('')
      } catch (err: any) {
        if (active) setLoadErr(err?.message || 'Failed to load node')
      }
    }
    void load()
    const timer = setInterval(load, 5000)
    return () => {
      active = false
      clearInterval(timer)
    }
  }, [nodeId])

  const runShell = async (cmd: string) => {
    setBusy(true)
    try {
      const res = await apiFetch<{ stdout: string; stderr?: string; error?: string }>(
        `/api/v1/nodes/${nodeId}/command`,
        {
          method: 'POST',
          body: JSON.stringify({ action: 'shell_exec', target: cmd }),
        }
      )
      setOutput((prev) => `${prev ? prev + '\n' : ''}$ ${cmd}\n${res.stdout || res.error || ''}`)
    } catch (err: any) {
      setOutput((prev) => `${prev ? prev + '\n' : ''}$ ${cmd}\nError: ${err.message}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex h-screen flex-col bg-canvas text-ink-primary">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-hairline bg-surface-outer px-4 py-2.5">
        <div className="flex flex-wrap items-center gap-3">
          <button
            type="button"
            onClick={onExit}
            className="inline-flex items-center gap-1.5 rounded-[10px] border border-hairline bg-canvas px-3 py-1.5 text-xs font-medium text-ink-primary transition hover:bg-surface-tile"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            <span>Dashboard</span>
          </button>
          <span className="flex items-center gap-2">
            <NodosLogo variant="tension-arc" size={20} />
            <span className="text-sm font-semibold">{node?.name || nodeId}</span>
          </span>
          <StatusBadge status={connected ? 'online' : node?.status || 'offline'} />
          {node?.spec?.os && (
            <span className="hidden text-xs text-ink-secondary md:inline">
              {node.spec.os} · {node.spec.kernel} · {node.spec.arch}
            </span>
          )}
        </div>
        {loadErr && <span className="text-xs font-medium text-vermilion">{loadErr}</span>}
      </header>

      <div className="min-h-0 flex-1">
        <TerminalPanel
          title={`ssh ${node?.name || nodeId}`}
          subtitle={node?.hostname}
          output={output}
          interactive
          loading={busy}
          fullHeight
          promptHost={node?.name || nodeId}
          onRunCommand={runShell}
          onClear={() => setOutput('')}
        />
      </div>
    </div>
  )
}
