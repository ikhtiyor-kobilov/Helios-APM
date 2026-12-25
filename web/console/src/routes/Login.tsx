import { useCallback, useEffect, useId, useState } from 'react'
import type { CSSProperties, FocusEvent, FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router'

import { ApiError } from '../lib/api'
import { pathHere } from '../lib/safeLink'
import { useAuth } from '../auth/AuthProvider'
import { BrandMark } from '../shell/BrandMark'
import { useI18n } from '../i18n/I18nProvider'
import type { GraphPhase } from '../login-graph/motion'
import { GraphBackdrop, IGNORE_ATTR } from '../login-graph/GraphBackdrop'
// The login screen's faces (see --font-ui in tokens.css). Imported here
// rather than globally so the rest of the console never asks for them.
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
    if (error.code === 'second_factor_invalid') return t('login.error.code')
    if (error.status === 423) return t('login.error.locked')
    if (error.status === 429) return t('login.error.throttled')
    if (error.status === 403) return t('login.error.disabled')
    if (error.status === 401) return t('login.error.wrong')
    return error.message
  }
  return t('login.error.unreachable')
}

export function Login() {
  const { t } = useI18n()
  const { principal, login, ready } = useAuth()
  const navigate = useNavigate()
  const { search } = useLocation()

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  // null until the server says this account has a second step; then the
  // password field gives way to the code field and both are sent again.
  const [code, setCode] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [succeeded, setSucceeded] = useState(false)
  const [focused, setFocused] = useState(false)
  const [reveal, setReveal] = useState(false)
  const [forgot, setForgot] = useState(false)
  const ids = useId()

  const next = pathHere(new URLSearchParams(search).get('next'))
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
  // has just signed in here, though: their principal arrives while the graph
  // is still playing its success, and it is that which says when to go.
  if (ready && principal && !submitting && !succeeded) return <Navigate to={next} replace />

  const phase: GraphPhase = succeeded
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

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    // A shown password goes back behind its dots the moment it is sent: the
    // wait for the server is exactly when somebody looks away from the screen.
    setReveal(false)
    setSubmitting(true)
    setError(null)
    try {
      await login(email, password, code ?? undefined)
      setSucceeded(true)
    } catch (failure) {
      if (failure instanceof ApiError && failure.code === 'second_factor_required') {
        setCode('')
        return
      }
      setError(explain(failure, t))
    } finally {
      setSubmitting(false)
    }
  }

  // Everything enters in one order, top to bottom, a beat apart.
  const step = (n: number) => ({ '--step': n }) as CSSProperties

  return (
    <main className="login" data-phase={phase}>
      <GraphBackdrop phase={phase} onSettled={leave} />

      <section className="login-panel" {...{ [IGNORE_ATTR]: '' }}>
        <div className="login-brand login-enter" style={step(0)}>
          <BrandMark />
          <span className="brand-name">SIRIUS</span>
        </div>

        <div className="login-body">
          <h1 className="login-headline login-enter" style={step(0.5)}>
            {t('login.headline')}
          </h1>
          <p className="login-lede login-enter" style={step(1)}>
            {t('login.lede')}
          </p>

          <form
            className="login-form"
            aria-label={t('login.title')}
            data-invalid={error ? '' : undefined}
            onSubmit={onSubmit}
            onFocus={() => setFocused(true)}
            onBlur={onBlur}
          >
            <div className="login-field login-enter" style={step(1.5)}>
              <div className="login-field-head">
                <label htmlFor={`${ids}-email`}>{t('login.email')}</label>
              </div>
              <input
                id={`${ids}-email`}
                type="email"
                name="email"
                autoComplete="email"
                inputMode="email"
                spellCheck={false}
                required
                value={email}
                onChange={(event) => setEmail(event.target.value)}
              />
            </div>

            {code !== null && (
              <div className="login-field">
                <label htmlFor={`${ids}-code`}>{t('login.code')}</label>
                <div className="login-input">
                  <input
                    id={`${ids}-code`}
                    name="one-time-code"
                    autoComplete="one-time-code"
                    autoFocus
                    required
                    spellCheck={false}
                    aria-describedby={`${ids}-code-help`}
                    value={code}
                    onChange={(event) => setCode(event.target.value)}
                  />
                </div>
                <p id={`${ids}-code-help`} className="login-help">
                  {t('login.codeHelp')}
                </p>
              </div>
            )}

            <div className="login-field login-enter" style={step(2)} hidden={code !== null}>
              <div className="login-field-head">
                <label htmlFor={`${ids}-password`}>{t('login.password')}</label>
                {/* SIRIUS sends no reset emails, so this does not pretend to:
                    it says who can let somebody back in. */}
                <button
                  type="button"
                  className="login-link"
                  aria-expanded={forgot}
                  aria-controls={`${ids}-forgot`}
                  onClick={() => setForgot((open) => !open)}
                >
                  {t('login.forgot')}
                </button>
              </div>
              <div className="login-input">
                <input
                  id={`${ids}-password`}
                  type={reveal ? 'text' : 'password'}
                  name="password"
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                />
                <button
                  type="button"
                  className="login-reveal"
                  aria-label={reveal ? t('login.hidePassword') : t('login.showPassword')}
                  aria-pressed={reveal}
                  onClick={() => setReveal((shown) => !shown)}
                >
                  {reveal ? t('login.hide') : t('login.show')}
                </button>
              </div>
              <p id={`${ids}-forgot`} className="login-help" hidden={!forgot}>
                {t('login.forgotHelp')}
              </p>
            </div>

            {error && (
              <p className="login-error" role="alert">
                {error}
              </p>
            )}

            <button
              className="login-submit login-enter"
              style={step(2.5)}
              type="submit"
              disabled={submitting || succeeded}
            >
              <span>{submitting ? t('login.submitting') : t('login.submit')}</span>
              <svg className="login-submit-arrow" viewBox="0 0 20 20" aria-hidden="true">
                <path d="M3 10h13M11 4.5 16.5 10 11 15.5" />
              </svg>
            </button>
          </form>

          {/* Accounts are created by an administrator or by invitation;
              there is no sign-up to link to, so the page says how in. */}
          <p className="login-note login-enter" style={step(3)}>
            {t('login.noAccount')}
          </p>
        </div>
      </section>
    </main>
  )
}
