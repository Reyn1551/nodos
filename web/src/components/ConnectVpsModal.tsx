import { useState } from 'react'
import { apiFetch } from '../lib/api'
import { btnPrimary, CodeBlock, Field, inputCls, Modal, Notice, Spinner } from './ui'

/** Single quotes keep the shell from reading anything inside the name. */
function shellQuote(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`
}

export function ConnectVpsModal({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState('')
  const [url, setURL] = useState('')
  const [enroll, setEnroll] = useState<{ token: string; name: string } | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const generate = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const nodeName = name.trim()
      const res = await apiFetch<{ install_command: string; token: string }>('/api/v1/nodes/bootstrap-token', {
        method: 'POST',
        body: JSON.stringify({ node_name: nodeName }),
      })
      setURL(res.install_command.match(/https?:\/\/[^/\s]+/)?.[0] || window.location.origin)
      setEnroll({ token: res.token, name: nodeName })
    } catch (err: any) {
      setError(err?.message || 'Could not create the command')
    } finally {
      setBusy(false)
    }
  }

  const base = (url || window.location.origin).trim().replace(/\/+$/, '')
  const args = enroll ? `--server ${base} --token ${enroll.token}${enroll.name ? ` --node-name ${shellQuote(enroll.name)}` : ''}` : ''
  const localOnly = /^https?:\/\/(localhost|127\.0\.0\.1)(:|\/|$)/i.test(base)

  return (
    <Modal wide title="Connect a Linux VPS" description="The agent connects out to Nodos, so no port has to be opened on the VPS." onClose={onClose}>
      {!enroll ? (
        <form onSubmit={generate} className="space-y-4">
          <Field label="Name (optional)" hint="Left empty, the server's hostname is used.">
            {(id) => <input id={id} data-autofocus value={name} onChange={(e) => setName(e.target.value)} placeholder="vps-sgp-prod-01" className={inputCls} />}
          </Field>
          {error && <Notice tone="error">{error}</Notice>}
          <button type="submit" disabled={busy} className={`${btnPrimary} w-full`}>
            {busy && <Spinner />} Create install command
          </button>
        </form>
      ) : (
        <div className="space-y-4">
          <Field label="Nodos address, as the VPS sees it">
            {(id) => <input id={id} value={url} onChange={(e) => setURL(e.target.value)} placeholder="https://nodos.example.com" className={`${inputCls} font-mono`} />}
          </Field>
          {localOnly && (
            <Notice tone="warn">
              A remote VPS cannot reach this address. Use your public domain or IP, or keep it and open a reverse tunnel first:{' '}
              <code className="font-mono">ssh -R 18080:127.0.0.1:18080 your-vps</code>
            </Notice>
          )}
          <div>
            <p className="mb-1.5 text-sm font-medium">Run this on the VPS</p>
            <CodeBlock label="Install command" text={`curl -fsSL ${base}/install.sh | sudo sh -s -- ${args}`} />
            <p className="mt-1.5 text-xs text-ink-secondary">Installs the agent as a systemd service. The token works once. The VPS shows up here within a minute.</p>
          </div>
          <details className="rounded-[12px] border border-hairline px-3">
            <summary className="flex items-center text-sm font-medium">Run the agent by hand instead</summary>
            <div className="pb-3">
              <CodeBlock label="Manual command" text={`nodos-agent ${args}`} />
            </div>
          </details>
        </div>
      )}
    </Modal>
  )
}
