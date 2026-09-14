import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createUser, deleteUser, getUsers, updateUser } from '../../lib/api'
import type { AdminUser, Role } from '../../lib/api'
import { useAuth } from '../../auth/AuthProvider'
import './users.css'

/*
 * Enough user administration to add the second person. The full screens —
 * invitations, teams, service bindings — are phase 11; this exists so an owner
 * is not the only account an instance can ever have.
 */

const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

export function Users() {
  const { principal } = useAuth()
  const [users, setUsers] = useState<AdminUser[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [password, setPassword] = useState('')

  const load = useCallback(async () => {
    try {
      const response = await getUsers()
      setUsers(response.users)
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The user list could not be read.')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await createUser({ email, display_name: displayName || email, role, password })
      setEmail('')
      setDisplayName('')
      setPassword('')
      setRole('viewer')
      await load()
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The account could not be created.')
    } finally {
      setBusy(false)
    }
  }

  async function change(user: AdminUser, patch: { role?: Role; is_active?: boolean }) {
    try {
      await updateUser(user.id, patch)
      await load()
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The change could not be applied.')
    }
  }

  async function remove(user: AdminUser) {
    if (!window.confirm(`Delete ${user.email}? Their sessions end immediately.`)) return
    try {
      await deleteUser(user.id)
      await load()
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The account could not be deleted.')
    }
  }

  return (
    <section className="users">
      <header className="users-header">
        <h1>Users</h1>
        <p className="users-note">
          Roles are fixed: a viewer reads, an editor writes, an admin runs the
          instance, an owner decides who else may.
        </p>
      </header>

      {error && (
        <p className="users-error" role="alert">
          {error}
        </p>
      )}

      {/* Every control carries a visible label. Before this the four of them
          had a placeholder and the role had nothing at all, which meant the
          form could not be read out, could not be filled in by name, and lost
          the only hint it had the moment somebody started typing. The
          placeholders stay where they say something the label does not — the
          password's minimum length, the shape of the value. */}
      <form className="users-create" onSubmit={onCreate}>
        <label className="users-field">
          <span>Email</span>
          <input
            type="email"
            placeholder="sre@example.com"
            autoComplete="off"
            required
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </label>
        <label className="users-field">
          <span>Display name</span>
          <input
            type="text"
            autoComplete="off"
            value={displayName}
            onChange={(event) => setDisplayName(event.target.value)}
          />
        </label>
        <label className="users-field">
          <span>Role</span>
          <select value={role} onChange={(event) => setRole(event.target.value as Role)}>
            {ROLES.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <label className="users-field">
          <span>Password</span>
          <input
            type="password"
            placeholder="12+ characters"
            autoComplete="new-password"
            required
            minLength={12}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </label>
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Adding…' : 'Add user'}
        </button>
      </form>

      <table className="users-table">
        <thead>
          <tr>
            <th scope="col">Email</th>
            <th scope="col">Name</th>
            <th scope="col">Role</th>
            <th scope="col">State</th>
            <th scope="col">Last login</th>
            <th scope="col"><span className="visually-hidden">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {users.map((user) => {
            // The API refuses these too; disabling them here just stops the
            // click that was always going to fail.
            const isSelf = user.id === principal?.user.id
            return (
              <tr key={user.id}>
                <td>{user.email}</td>
                <td>{user.display_name}</td>
                <td>
                  <select
                    aria-label={`Role of ${user.email}`}
                    value={user.role}
                    disabled={isSelf}
                    onChange={(event) => void change(user, { role: event.target.value as Role })}
                  >
                    {ROLES.map((name) => (
                      <option key={name} value={name}>
                        {name}
                      </option>
                    ))}
                  </select>
                </td>
                <td>{user.is_active ? 'active' : 'disabled'}</td>
                <td className="num">{user.last_login_at ? user.last_login_at.slice(0, 16).replace('T', ' ') : '—'}</td>
                <td className="users-actions">
                  <button
                    type="button"
                    className="button"
                    disabled={isSelf}
                    onClick={() => void change(user, { is_active: !user.is_active })}
                  >
                    {user.is_active ? 'Disable' : 'Enable'}
                  </button>
                  <button type="button" className="button" disabled={isSelf} onClick={() => void remove(user)}>
                    Delete
                  </button>
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </section>
  )
}
