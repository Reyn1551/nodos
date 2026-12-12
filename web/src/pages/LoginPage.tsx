import { useState } from 'react'
import { ArrowRight, ShieldCheck } from 'lucide-react'
import { apiFetch, setToken } from '../lib/api'
import { User } from '../types'
import { NodosLogo } from '../components/NodosLogo'

interface LoginPageProps {
  onSuccess: (user: User) => void
}

export function LoginPage({ onSuccess }: LoginPageProps) {
  const [email, setEmail] = useState('admin@nodos.local')
  const [password, setPassword] = useState('nodos-admin-123')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      const res = await apiFetch<{ token: string; user: User }>('/api/v1/auth/login', {
        method: 'POST',
        body: JSON.stringify({ email, password }),
      })
      setToken(res.token)
      onSuccess(res.user)
    } catch (err: any) {
      setError(err.message || 'Login failed')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-graph-paper p-6">
      <div className="grid w-full max-w-4xl overflow-hidden rounded-[36px] border border-hairline bg-canvas shadow-card-float md:grid-cols-2">
        <div className="flex flex-col justify-between border-b border-hairline bg-graph-paper p-9 text-ink-primary md:border-b-0 md:border-r">
          <div className="flex items-center gap-3">
            <span className="flex h-10 w-10 items-center justify-center rounded-[14px] border border-hairline bg-canvas shadow-xs">
              <NodosLogo variant="tension-arc" size={28} />
            </span>
            <span className="text-2xl font-semibold tracking-tight">nodos</span>
          </div>

          <div className="my-10 space-y-4">
            <span className="inline-block rounded-full bg-amber px-3 py-1 text-xs font-semibold text-dark-base">
              Unified Infrastructure Control
            </span>
            <h1 className="text-4xl font-medium leading-[1.08] tracking-tight">
              Every VPS and project{' '}
              <span className="text-ink-display-muted">connected in one place.</span>
            </h1>
            <p className="text-sm leading-relaxed text-ink-secondary">
              Monitor host telemetry, Docker stacks, PostgreSQL backups, systemd services, deployments, and API latency from a single Go control plane.
            </p>
          </div>

          <div className="flex items-center gap-2 text-xs text-ink-secondary">
            <ShieldCheck className="h-4 w-4 text-emerald" />
            <span>Encrypted Secrets Vault · Outbound-Only Host Agent</span>
          </div>
        </div>

        <div className="flex flex-col justify-center p-9 sm:p-11">
          <h2 className="text-2xl font-semibold tracking-tight text-ink-primary">Sign in</h2>
          <p className="mt-1.5 text-sm text-ink-secondary">
            Enter your control plane credentials to manage your fleet.
          </p>

          <form onSubmit={handleSubmit} className="mt-7 space-y-4">
            <div>
              <label className="block text-xs font-medium text-ink-secondary">Email address</label>
              <input
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-4 py-3 text-sm text-ink-primary focus:outline-2 focus:outline-vermilion"
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-ink-secondary">Password</label>
              <input
                type="password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-4 py-3 text-sm text-ink-primary focus:outline-2 focus:outline-vermilion"
              />
            </div>

            {error && (
              <div className="rounded-[14px] bg-vermilion/10 px-4 py-2.5 text-xs font-medium text-vermilion">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="flex w-full items-center justify-center gap-2 rounded-[14px] bg-vermilion px-5 py-3 text-sm font-semibold text-white transition hover:brightness-110 disabled:opacity-50"
            >
              <span>{loading ? 'Signing in...' : 'Access Control Plane'}</span>
              <ArrowRight className="h-4 w-4" />
            </button>
          </form>

          <div className="mt-6 rounded-[14px] bg-surface-outer p-3.5 text-xs text-ink-secondary">
            Default local admin: <span className="font-mono text-ink-primary">admin@nodos.local</span> /{' '}
            <span className="font-mono text-ink-primary">nodos-admin-123</span>
          </div>
        </div>
      </div>
    </div>
  )
}
