import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import { ApiError, acceptInvitation, getInvitation } from '../lib/api'
import type { PendingInvitation } from '../lib/api'
import { GraphBackdrop } from '../login-graph/GraphBackdrop'
import { BrandMark } from '../shell/BrandMark'
import './login.css'

/*
 * The page an invited person lands on, drawn as the sign-in page is: it is the
 * first screen of SIRIUS they see and the next one is that.
 *
 * It sits outside the auth guard, because the whole point is that they do not
 * have an account yet. Accepting creates the account and sends them to the
 * login form rather than signing them in: one path mints sessions, and it is
 * the one that counts failed attempts.
 */

export function AcceptInvitation() {
  const { t, tx } = useI18n()
  const { token = '' } = useParams()
  const [invitation, setInvitation] = useState<PendingInvitation | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  const [displayName, setDisplayName] = useState('')
  const [password, setPassword] = useState('')

  useEffect(() => {
    getInvitation(token)
      .then((pending) => {
        setInvitation(pending)
        setError(null)
      })
      .catch(() => setError(t('invite.invalid')))
  }, [token])

  async function onAccept(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await acceptInvitation(token, { display_name: displayName, password })
      setDone(true)
      setError(null)
    } catch (failure) {
      setError(
        failure instanceof ApiError ? failure.message : t('invite.failed'),
      )
    } finally {
      setBusy(false)
    }
  }

  // A link the server refused has nothing to fill in.
  const refused = error !== null && invitation === null

  return (
    <main className="login">
      <GraphBackdrop phase={done ? 'focus' : error ? 'error' : busy ? 'submitting' : 'idle'} onSettled={() => {}} />

      <section className="login-panel">
        <div className="login-brand">
          <BrandMark />
          <span className="brand-name">SIRIUS</span>
        </div>

        <div className="login-body">
          <h1 className="login-headline">{done ? t('invite.ready') : t('invite.join')}</h1>

          {done ? (
            <>
              <p className="login-lede">{t('invite.ready.note', { email: invitation?.email ?? '' })}</p>
              <Link className="login-submit" to="/login">
                {t('invite.goToSignIn')}
              </Link>
            </>
          ) : (
            <>
              <p className="login-lede">
                {invitation
                  ? tx('invite.invitedAs', {
                      email: <strong>{invitation.email}</strong>,
                      role: t(`role.${invitation.role}`),
                    })
                  : // Only while the answer is out: a link the API refused said
                    // "Checking the link…" under its own error for good.
                    !error && t('invite.checking')}
              </p>

              {refused ? (
                <>
                  <p className="login-error" role="alert">
                    {error}
                  </p>
                  <Link className="login-submit" to="/login">
                    {t('invite.goToSignIn')}
                  </Link>
                </>
              ) : (
                <form className="login-form" data-invalid={error ? '' : undefined} onSubmit={onAccept}>
                  <div className="login-field">
                    <label htmlFor="display-name">{t('invite.yourName')}</label>
                    <input
                      id="display-name"
                      type="text"
                      autoComplete="name"
                      value={displayName}
                      onChange={(event) => setDisplayName(event.target.value)}
                    />
                  </div>

                  <div className="login-field">
                    <label htmlFor="password">{t('invite.password')}</label>
                    <input
                      id="password"
                      type="password"
                      required
                      minLength={12}
                      autoComplete="new-password"
                      aria-describedby="password-note"
                      value={password}
                      onChange={(event) => setPassword(event.target.value)}
                    />
                    <p id="password-note" className="login-help">
                      {t('invite.passwordNote')}
                    </p>
                  </div>

                  {error && (
                    <p className="login-error" role="alert">
                      {error}
                    </p>
                  )}

                  <button className="login-submit" type="submit" disabled={busy || !invitation}>
                    {busy ? t('invite.submitting') : t('invite.submit')}
                  </button>
                </form>
              )}
            </>
          )}
        </div>
      </section>
    </main>
  )
}
