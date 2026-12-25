import { useState } from 'react'
import { ArrowRight, ShieldCheck } from 'lucide-react'
import { apiFetch, setToken } from '../lib/api'
import { User } from '../types'
import { NodosLogo } from '../components/NodosLogo'
import { btnPrimary, Field, inputCls, Notice, Spinner } from '../components/ui'

interface LoginPageProps {
  onSuccess: (user: User) => void
  /** Why the visitor is here, when they did not choose to be. */
  notice?: string
}

export function LoginPage({ onSuccess, notice }: LoginPageProps) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [challengeToken, setChallengeToken] = useState('')
  const [otp, setOtp] = useState('')
  const [useRecovery, setUseRecovery] = useState(false)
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
      <div className="grid grid-cols-1 w-full max-w-4xl overflow-hidden rounded-[36px] border border-hairline bg-canvas shadow-card-float md:grid-cols-2">
        <div className="flex flex-col justify-between border-b border-hairline bg-graph-paper p-9 text-ink-primary md:border-b-0 md:border-r">
          <div className="flex items-center gap-3">
            <span className="flex h-10 w-10 items-center justify-center rounded-[14px] border border-hairline bg-canvas shadow-xs">
              <NodosLogo variant="tension-arc" size={28} />
            </span>
            <span className="text-2xl font-semibold tracking-tight">nodos</span>
          </div>

          <div className="my-10 space-y-4">
            <span className="inline-block rounded-full bg-amber px-3 py-1 text-xs font-semibold text-dark-base">
              Servers, projects and backups
            </span>
            <h1 className="text-4xl font-medium leading-[1.08] tracking-tight">
              Every VPS and project{' '}
              <span className="text-ink-display-muted">connected in one place.</span>
            </h1>
            <p className="text-sm leading-relaxed text-ink-secondary">
              See the load, security, containers, backups, deploys and uptime of everything you run, and what needs fixing first.
            </p>
          </div>

          <div className="flex items-center gap-2 text-xs text-ink-secondary">
            <ShieldCheck className="h-4 w-4 text-ok" />
            <span>Encrypted secrets, agents that only connect outward</span>
          </div>
        </div>

        <div className="flex flex-col justify-center p-9 sm:p-11">
          <h2 className="text-2xl font-semibold tracking-tight text-ink-primary">{challengeToken ? 'One more step' : 'Sign in'}</h2>
          <p className="mt-1.5 text-sm text-ink-secondary">
            {!challengeToken
              ? 'Use your Nodos email and password.'
              : useRecovery
                ? 'Enter one of the recovery codes you saved. It works once.'
                : 'Enter the 6-digit code from your authenticator app.'}
          </p>
          {notice && !challengeToken && (
            <div className="mt-4">
              <Notice tone="info">{notice}</Notice>
            </div>
          )}

          <form onSubmit={handleSubmit} className="mt-6 space-y-4">
            {!challengeToken ? (
              <>
                <Field label="Email address">
                  {(id) => <input id={id} type="email" required autoFocus autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} className={inputCls} />}
                </Field>
                <Field label="Password">
                  {(id) => <input id={id} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className={inputCls} />}
                </Field>
              </>
            ) : (
              <>
                <Field key={String(useRecovery)} label={useRecovery ? 'Recovery code' : '6-digit code'}>
                  {(id) => (
                    <input
                      id={id}
                      required
                      autoFocus
                      autoComplete="one-time-code"
                      inputMode={useRecovery ? 'text' : 'numeric'}
                      maxLength={useRecovery ? 20 : 6}
                      value={otp}
                      onChange={(e) => setOtp(useRecovery ? e.target.value : e.target.value.replace(/\D/g, ''))}
                      className={`${inputCls} font-mono text-lg tracking-widest`}
                    />
                  )}
                </Field>
                <div className="flex flex-wrap justify-between gap-x-4">
                  <button
                    type="button"
                    onClick={() => {
                      setUseRecovery(!useRecovery)
                      setOtp('')
                      setError('')
                    }}
                    className="text-sm font-medium text-accent underline"
                  >
                    {useRecovery ? 'Use the authenticator app' : 'Use a recovery code'}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setChallengeToken('')
                      setUseRecovery(false)
                      setOtp('')
                      setError('')
                    }}
                    className="text-sm font-medium text-ink-secondary hover:text-ink-primary"
                  >
                    Start over
                  </button>
                </div>
              </>
            )}

            {error && <Notice tone="error">{error}</Notice>}

            <button type="submit" disabled={loading} className={`${btnPrimary} w-full`}>
              {loading ? <Spinner /> : null}
              {loading ? 'Checking' : 'Sign in'}
              {!loading && <ArrowRight className="h-4 w-4" aria-hidden="true" />}
            </button>
          </form>
        </div>
      </div>
    </div>
  )
}
