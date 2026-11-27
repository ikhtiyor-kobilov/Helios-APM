import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import { ApiError, acceptInvitation, getInvitation } from '../lib/api'
import type { PendingInvitation } from '../lib/api'
import './login.css'

/*
 * The page an invited person lands on.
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

  if (done) {
    return (
      <main className="login">
        <div className="login-card">
          <h1>{t('invite.ready')}</h1>
          <p className="login-note">
            {t('invite.ready.note', { email: invitation?.email ?? '' })}
          </p>
          <Link className="button button-primary" to="/login">
            {t('invite.goToSignIn')}
          </Link>
        </div>
      </main>
    )
  }

  return (
    <main className="login">
      <form className="login-card" onSubmit={onAccept}>
        <h1>{t('invite.join')}</h1>
        {invitation ? (
          <p className="login-note">
            {tx('invite.invitedAs', {
              email: <strong>{invitation.email}</strong>,
              role: t(`role.${invitation.role}`),
            })}
          </p>
        ) : (
          // Only while the answer is out: a link the API refused said
          // "Checking the link…" under its own error for good.
          !error && <p className="login-note">{t('invite.checking')}</p>
        )}

        {error && (
          <p className="login-error" role="alert">
            {error}
          </p>
        )}

        <label htmlFor="display-name">{t('invite.yourName')}</label>
        <input
          id="display-name"
          type="text"
          autoComplete="name"
          value={displayName}
          onChange={(event) => setDisplayName(event.target.value)}
        />

        <label htmlFor="password">{t('invite.password')}</label>
        <input
          id="password"
          type="password"
          required
          minLength={12}
          autoComplete="new-password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
        />
        <p className="login-note">{t('invite.passwordNote')}</p>

        <button className="button button-primary" type="submit" disabled={busy || !invitation}>
          {busy ? t('invite.submitting') : t('invite.submit')}
        </button>
      </form>
    </main>
  )
}
