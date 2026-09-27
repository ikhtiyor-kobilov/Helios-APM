import { useCallback, useEffect, useRef, useState } from 'react'
import type { FocusEvent, FormEvent, KeyboardEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router'

import { ApiError } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { BrandMark } from '../shell/BrandMark'
import { useI18n } from '../i18n/I18nProvider'
import { EclipseBackdrop } from '../login-scene/EclipseBackdrop'
import type { EclipsePhase } from '../login-scene/phase'
import './login.css'

/*
 * The login screen sits outside the shell: there is nothing to navigate to
 * until somebody is signed in, and a sidebar of links that all 401 is worse
 * than no sidebar.
 */

/** Turns the API's refusal into a sentence that says what to do next. The
 *  distinctions the server draws are the ones worth showing: a locked account
 *  and a wrong password call for different actions.
 *
 *  The status decides which sentence; the sentence itself comes from the
 *  catalogue, because this is the one screen somebody sees before they have
 *  had a chance to pick a language and the browser's is the only clue there
 *  is. `error.message` stays as the server wrote it: it is not ours to
 *  translate. */
function explain(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError) {
    if (error.status === 423) return t('login.error.locked')
    if (error.status === 429) return t('login.error.throttled')
    if (error.status === 403) return t('login.error.disabled')
    if (error.status === 401) return t('login.error.wrong')
    return error.message
  }
  return t('login.error.unreachable')
}

export function Login() {
  const { t, tx } = useI18n()
  const { principal, login, ready } = useAuth()
  const navigate = useNavigate()
  const { search } = useLocation()

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [succeeded, setSucceeded] = useState(false)
  const [focused, setFocused] = useState(false)
  const [pulse, setPulse] = useState(0)
  const cardRef = useRef<HTMLFormElement>(null)

  const next = new URLSearchParams(search).get('next') || '/'
  const leave = useCallback(() => navigate(next, { replace: true }), [navigate, next])

  // The success sequence is under a second, but it is the fifth sign-in of
  // somebody's incident too: any key or click goes straight through.
  useEffect(() => {
    if (!succeeded) return
    window.addEventListener('keydown', leave)
    window.addEventListener('pointerdown', leave)
    return () => {
      window.removeEventListener('keydown', leave)
      window.removeEventListener('pointerdown', leave)
    }
  }, [succeeded, leave])

  // Somebody already signed in has no business on this page, and bouncing them
  // is what makes the "next" round trip end where it started. Not somebody who
  // has just signed in here, though: their principal arrives while the eclipse
  // is still playing, and it is the eclipse that says when to go.
  if (ready && principal && !submitting && !succeeded) return <Navigate to={next} replace />

  const phase: EclipsePhase = succeeded
    ? 'success'
    : submitting
      ? 'submitting'
      : error
        ? 'error'
        : focused
          ? 'focus'
          : 'idle'

  // Moving between the two fields is still typing; only leaving the form is not.
  function onBlur(event: FocusEvent<HTMLFormElement>) {
    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false)
  }

  // Keys that change a field, not the ones that move between them.
  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    if (event.key.length === 1 || event.key === 'Backspace' || event.key === 'Delete') {
      setPulse((count) => count + 1)
    }
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    setError(null)
    try {
      await login(email, password)
      setSucceeded(true)
    } catch (failure) {
      setError(explain(failure, t))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className="login" data-phase={phase}>
      <EclipseBackdrop phase={phase} pulse={pulse} moonRef={cardRef} onSettled={leave} />
      <form
        ref={cardRef}
        className="login-card"
        onSubmit={onSubmit}
        onFocus={() => setFocused(true)}
        onBlur={onBlur}
        onKeyDown={onKeyDown}
      >
        <div className="login-brand">
          <BrandMark />
          <span className="brand-name">HELIOS</span>
        </div>
        <h1 className="login-title">{t('login.title')}</h1>

        <label className="login-field">
          <span>{t('login.email')}</span>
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
          <span>{t('login.password')}</span>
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

        <button className="button button-primary" type="submit" disabled={submitting || succeeded}>
          {submitting ? t('login.submitting') : t('login.submit')}
        </button>

        <p className="login-note">
          {tx('login.note', { command: <code>helios bootstrap</code> })}
        </p>
      </form>
    </main>
  )
}
