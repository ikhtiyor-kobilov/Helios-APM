import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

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
      .catch(() => setError('This invitation link is not valid. Ask for a new one.'))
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
        failure instanceof ApiError ? failure.message : 'The account could not be created.',
      )
    } finally {
      setBusy(false)
    }
  }

  if (done) {
    return (
      <main className="login">
        <div className="login-card">
          <h1>Account ready</h1>
          <p className="login-note">
            Sign in with {invitation?.email} and the password you just chose.
          </p>
          <Link className="button button-primary" to="/login">
            Go to sign in
          </Link>
        </div>
      </main>
    )
  }

  return (
    <main className="login">
      <form className="login-card" onSubmit={onAccept}>
        <h1>Join HELIOS</h1>
        {invitation ? (
          <p className="login-note">
            You were invited as <strong>{invitation.email}</strong> with the{' '}
            {invitation.role} role.
          </p>
        ) : (
          <p className="login-note">Checking the link…</p>
        )}

        {error && (
          <p className="login-error" role="alert">
            {error}
          </p>
        )}

        <label htmlFor="display-name">Your name</label>
        <input
          id="display-name"
          type="text"
          autoComplete="name"
          value={displayName}
          onChange={(event) => setDisplayName(event.target.value)}
        />

        <label htmlFor="password">Password</label>
        <input
          id="password"
          type="password"
          required
          minLength={12}
          autoComplete="new-password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
        />
        <p className="login-note">At least twelve characters. A passphrase is easiest.</p>

        <button className="button button-primary" type="submit" disabled={busy || !invitation}>
          {busy ? 'Creating…' : 'Create my account'}
        </button>
      </form>
    </main>
  )
}
