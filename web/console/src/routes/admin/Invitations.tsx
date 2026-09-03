import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  createInvitation,
  deleteInvitation,
  getInvitations,
} from '../../lib/api'
import type { Invitation, Role } from '../../lib/api'
import './admin.css'

/*
 * Invitations.
 *
 * The link is shown once and never again, so it gets a box that stays on screen
 * until it is dismissed rather than a toast that disappears while somebody is
 * still finding the chat window to paste it into.
 */

const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

export function Invitations() {
  const [invitations, setInvitations] = useState<Invitation[]>([])
  const [error, setError] = useState<string | null>(null)
  const [link, setLink] = useState<{ email: string; url: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const [email, setEmail] = useState('')
  const [role, setRole] = useState<Role>('viewer')

  const load = useCallback(async () => {
    try {
      const response = await getInvitations()
      setInvitations(response.invitations ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The invitations could not be read.')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function onInvite(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const created = await createInvitation({ email, role })
      // Absolute, because the person receiving it is not on this page and a
      // path alone is not something they can click.
      setLink({ email: created.invitation.email, url: `${window.location.origin}${created.link_shown_once}` })
      setEmail('')
      setError(null)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The invitation could not be created.')
    } finally {
      setBusy(false)
    }
  }

  async function withdraw(invitation: Invitation) {
    try {
      await deleteInvitation(invitation.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The invitation could not be withdrawn.')
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        An invitation is a single-use link that expires in a week. It is the way
        to add somebody without handing them a password over chat.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {link && (
        <div className="admin-secret">
          <strong>Send this to {link.email}:</strong>
          <code>{link.url}</code>
          <button
            type="button"
            className="button"
            onClick={() => void navigator.clipboard?.writeText(link.url)}
          >
            Copy
          </button>
          <button type="button" className="button" onClick={() => setLink(null)}>
            Dismiss
          </button>
        </div>
      )}

      <form className="admin-form" onSubmit={onInvite}>
        <input
          type="email"
          required
          placeholder="email"
          aria-label="Email to invite"
          value={email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <select
          aria-label="Role"
          value={role}
          onChange={(event) => setRole(event.target.value as Role)}
        >
          {ROLES.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </select>
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Inviting…' : 'Invite'}
        </button>
      </form>

      {invitations.length === 0 ? (
        <p className="admin-empty">Nobody has been invited yet.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Email</th>
              <th scope="col">Role</th>
              <th scope="col">Status</th>
              <th scope="col">Expires</th>
              <th scope="col">
                <span className="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {invitations.map((invitation) => (
              <tr key={invitation.id}>
                <td>{invitation.email}</td>
                <td>{invitation.role}</td>
                <td className={`admin-status-${invitation.status}`}>{invitation.status}</td>
                <td>{invitation.expires_at.slice(0, 10)}</td>
                <td className="admin-actions">
                  <button type="button" className="button" onClick={() => void withdraw(invitation)}>
                    {invitation.status === 'pending' ? 'Withdraw' : 'Remove'}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
