import { useState } from 'react'
import type { FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router'

import { ApiError } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import './login.css'

/*
 * The login screen sits outside the shell: there is nothing to navigate to
 * until somebody is signed in, and a sidebar of links that all 401 is worse
 * than no sidebar.
 */

/** Turns the API's refusal into a sentence that says what to do next. The
 *  distinctions the server draws are the ones worth showing: a locked account
 *  and a wrong password call for different actions. */
function explain(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 423) return 'This account is locked after repeated failures. Try again in a few minutes.'
    if (error.status === 429) return 'Too many attempts from this address. Wait a minute and try again.'
    if (error.status === 403) return 'This account has been disabled. Ask an administrator.'
    if (error.status === 401) return 'The email or password is wrong.'
    return error.message
  }
  return 'The console could not reach the API.'
}

export function Login() {
  const { principal, login, ready } = useAuth()
  const navigate = useNavigate()
  const { search } = useLocation()

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  const next = new URLSearchParams(search).get('next') || '/'

  // Somebody already signed in has no business on this page, and bouncing them
  // is what makes the "next" round trip end where it started.
  if (ready && principal) return <Navigate to={next} replace />

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    setError(null)
    try {
      await login(email, password)
      navigate(next, { replace: true })
    } catch (failure) {
      setError(explain(failure))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className="login">
      <form className="login-card" onSubmit={onSubmit}>
        <div className="login-brand">
          <span className="brand-mark" aria-hidden="true" />
          <span className="brand-name">HELIOS</span>
        </div>
        <h1 className="login-title">Sign in</h1>

        <label className="login-field">
          <span>Email</span>
          <input
            type="email"
            name="email"
            autoComplete="email"
            required
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </label>

        <label className="login-field">
          <span>Password</span>
          <input
            type="password"
            name="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </label>

        {error && (
          <p className="login-error" role="alert">
            {error}
          </p>
        )}

        <button className="button button-primary" type="submit" disabled={submitting}>
          {submitting ? 'Signing in…' : 'Sign in'}
        </button>

        <p className="login-note">
          No account? There is no self-service sign-up. An administrator creates
          accounts; the first one is created with <code>helios bootstrap</code>.
        </p>
      </form>
    </main>
  )
}
