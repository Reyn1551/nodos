import { useState } from 'react'
import { ArrowRight, ShieldCheck } from 'lucide-react'
import { apiFetch, setToken } from '../lib/api'
import { User } from '../types'
import { NodosLogo } from '../components/NodosLogo'

interface LoginPageProps {
  onSuccess: (user: User) => void
}

export function LoginPage({ onSuccess }: LoginPageProps) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [challengeToken, setChallengeToken] = useState('')
  const [otp, setOtp] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      if (challengeToken) {
        const res = await apiFetch<{ token: string; user: User }>('/api/v1/auth/login/totp', {
          method: 'POST',
          body: JSON.stringify({ challenge_token: challengeToken, otp: otp.trim() }),
        })
        setToken(res.token)
        onSuccess(res.user)
        return
      }
      const res = await apiFetch<{
        token?: string
        user?: User
        requires_totp?: boolean
        challenge_token?: string
      }>('/api/v1/auth/login', {
        method: 'POST',
        body: JSON.stringify({ email, password }),
      })
      if (res.requires_totp && res.challenge_token) {
        setChallengeToken(res.challenge_token)
        setOtp('')
        return
      }
      if (res.token && res.user) {
        setToken(res.token)
        onSuccess(res.user)
      }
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
          <h2 className="text-2xl font-semibold tracking-tight text-ink-primary">
            {challengeToken ? 'Authenticator verification' : 'Sign in'}
          </h2>
          <p className="mt-1.5 text-sm text-ink-secondary">
            {challengeToken
              ? 'Enter the 6-digit code from your authenticator app.'
              : 'Enter your control plane credentials to manage your fleet.'}
          </p>

          <form onSubmit={handleSubmit} className="mt-7 space-y-4">
            {!challengeToken ? (
              <>
                <div>
                  <label className="block text-xs font-medium text-ink-secondary">Email address</label>
                  <input
                    type="email"
                    required
                    autoComplete="username"
                    placeholder="admin@example.com"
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
                    autoComplete="current-password"
                    placeholder="••••••••••••"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-4 py-3 text-sm text-ink-primary focus:outline-2 focus:outline-vermilion"
                  />
                </div>
              </>
            ) : (
              <div>
                <label className="block text-xs font-medium text-ink-secondary">6-digit Authenticator OTP</label>
                <input
                  type="text"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  required
                  autoFocus
                  placeholder="123456"
                  value={otp}
                  onChange={(e) => setOtp(e.target.value.replace(/\D/g, '').slice(0, 6))}
                  className="mt-1.5 w-full rounded-[14px] bg-surface-tile px-4 py-3 font-mono text-lg tracking-[0.35em] text-ink-primary focus:outline-2 focus:outline-vermilion"
                />
                <button
                  type="button"
                  onClick={() => {
                    setChallengeToken('')
                    setOtp('')
                    setError('')
                  }}
                  className="mt-2 text-xs font-medium text-ink-secondary hover:text-ink-primary"
                >
                  Back to password login
                </button>
              </div>
            )}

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
              <span>{loading ? 'Verifying...' : challengeToken ? 'Verify & Sign in' : 'Access Control Plane'}</span>
              <ArrowRight className="h-4 w-4" />
            </button>
          </form>
        </div>
      </div>
    </div>
  )
}
