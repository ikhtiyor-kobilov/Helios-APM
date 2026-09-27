import { Fragment, useCallback, useEffect, useId, useState } from 'react'
import type { CSSProperties, FocusEvent, FormEvent, KeyboardEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router'

import { ApiError } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { BrandMark } from '../shell/BrandMark'
import { useI18n } from '../i18n/I18nProvider'
import type { SolarPhase } from '../login-scene/phase'
import { SolarBackdrop } from '../login-scene/SolarBackdrop'
// The login screen's faces (see --font-display in tokens.css). Imported here
// rather than globally so the rest of the console never asks for them.
import '@fontsource/instrument-serif/latin-400.css'
import '@fontsource/instrument-serif/latin-ext-400.css'
import '@fontsource/instrument-serif/latin-400-italic.css'
import '@fontsource/instrument-serif/latin-ext-400-italic.css'
import '@fontsource-variable/cormorant-garamond/wght.css'
import '@fontsource-variable/cormorant-garamond/wght-italic.css'
import '@fontsource-variable/geist/wght.css'
import '@fontsource-variable/geist-mono/wght.css'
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
  const [reveal, setReveal] = useState(false)
  const ids = useId()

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
  // has just signed in here, though: their principal arrives while the sun
  // is still playing, and it is the dive into the sun that says when to go.
  if (ready && principal && !submitting && !succeeded) return <Navigate to={next} replace />

  const phase: SolarPhase = succeeded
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
    // A shown password goes back behind its dots the moment it is sent: the
    // wait for the server is exactly when somebody looks away from the screen.
    setReveal(false)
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

  // The headline's lines come from the catalogue, so each language breaks
  // where its own phrase breaks; each line is masked and rises on its own.
  const headline = t('login.headline').split('\n')
  // Everything enters in one order, top to bottom, a beat apart.
  const step = (n: number) => ({ '--step': n }) as CSSProperties

  return (
    <main className="login" data-phase={phase}>
      <SolarBackdrop phase={phase} pulse={pulse} onSettled={leave} />

      <div className="login-column">
        <div className="login-brand login-enter" style={step(0)}>
          <BrandMark />
          <span className="brand-name">HELIOS</span>
        </div>

        <div className="login-body">
          <p className="login-eyebrow login-enter" style={step(1)}>
            {t('login.eyebrow')}
          </p>
          <h1 className="login-headline">
            {headline.map((line, index) => (
              <Fragment key={index}>
                {index > 0 && ' '}
                <span className="login-line">
                  <span style={step(1.5 + index * 0.6)}>{line}</span>
                </span>
              </Fragment>
            ))}
          </h1>

          <form
            className="login-form"
            // Named for screen readers only: on screen the button already
            // says "Sign in", and a heading saying it again above the fields
            // was the same words twice.
            aria-label={t('login.title')}
            data-invalid={error ? '' : undefined}
            onSubmit={onSubmit}
            onFocus={() => setFocused(true)}
            onBlur={onBlur}
            onKeyDown={onKeyDown}
          >
            {/* The input comes before its label so CSS can float the label
                off a focused or filled field; the placeholder is one space so
                :placeholder-shown can tell "empty" without any JS, which is
                what keeps a browser's autofill from printing under it. */}
            <div className="login-field login-enter" style={step(3.5)}>
              <input
                id={`${ids}-email`}
                type="email"
                name="email"
                autoComplete="email"
                placeholder=" "
                required
                value={email}
                onChange={(event) => setEmail(event.target.value)}
              />
              <label htmlFor={`${ids}-email`}>{t('login.email')}</label>
              <span className="login-field-line" aria-hidden="true" />
            </div>

            <div className="login-field login-enter" style={step(4)}>
              <input
                id={`${ids}-password`}
                type={reveal ? 'text' : 'password'}
                name="password"
                autoComplete="current-password"
                placeholder=" "
                required
                value={password}
                onChange={(event) => setPassword(event.target.value)}
              />
              <label htmlFor={`${ids}-password`}>{t('login.password')}</label>
              <span className="login-field-line" aria-hidden="true" />
              <button
                type="button"
                className="login-reveal"
                aria-label={reveal ? t('login.hidePassword') : t('login.showPassword')}
                onClick={() => setReveal((shown) => !shown)}
              >
                {reveal ? t('login.hide') : t('login.show')}
              </button>
            </div>

            {error && (
              <p className="login-error" role="alert">
                {error}
              </p>
            )}

            <button
              className="login-submit login-enter"
              style={step(4.5)}
              type="submit"
              disabled={submitting || succeeded}
            >
              <span>{submitting ? t('login.submitting') : t('login.submit')}</span>
              <svg className="login-submit-arrow" viewBox="0 0 20 20" aria-hidden="true">
                <path d="M3 10h13M11 4.5 16.5 10 11 15.5" />
              </svg>
            </button>
          </form>
        </div>

        <p className="login-note login-enter" style={step(5.5)}>
          {tx('login.note', { command: <code>helios bootstrap</code> })}
        </p>
      </div>

      {/* A caption for the picture, the way a plate in an atlas has one. It
          says nothing a screen reader user is missing. */}
      <p className="login-meta login-enter" style={step(6)} aria-hidden="true">
        {t('login.meta')}
      </p>
    </main>
  )
}
