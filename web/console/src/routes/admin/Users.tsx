import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createUser, deleteUser, getUsers, updateUser } from '../../lib/api'
import type { AdminUser, Role } from '../../lib/api'
import { Link } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import './users.css'
import { useT } from '../../i18n/I18nProvider'
import { NameSearch, useFilteredPage } from '../../ui/NameSearch'
import { Pager } from '../../ui/Pager'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'
import { Select } from '../../ui/Select'
import { SelectField } from '../../ui/Field'

/*
 * The people on this instance, and the form that adds one. What one of them may
 * see is on their own page (UserDetail), one click from their address.
 */

const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

const USERS_PER_PAGE = 25

/** What this account is narrowed to, in a word. */
function narrowOf(user: AdminUser, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (user.role === 'admin' || user.role === 'owner') return t('users.sees.everything')
  const denied = user.denied_sections?.length ?? 0
  const scope = user.scope_mode === 'teams' ? t('users.sees.some') : t('users.sees.everything')
  return denied > 0 ? t('users.sees.without', { scope, count: denied }) : scope
}

export function Users() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const { principal } = useAuth()
  const [users, setUsers] = useState<AdminUser[]>([])
  const { shown, page } = useFilteredPage(users, (user) => [user.email, user.display_name], USERS_PER_PAGE)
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
      setError(failure instanceof ApiError ? failure.message : t('admin.error.users'))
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
      setError(failure instanceof ApiError ? failure.message : t('admin.error.createUser'))
    } finally {
      setBusy(false)
    }
  }

  async function change(user: AdminUser, patch: { role?: Role; is_active?: boolean }) {
    try {
      await updateUser(user.id, patch)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.change'))
    }
  }

  async function remove(user: AdminUser) {
    const yes = await confirm({
      title: t('users.delete.title', { email: user.email }),
      body: t('users.delete.body'),
      confirmLabel: t('users.delete.confirm'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteUser(user.id)
      await load()
      toast.ok(t('users.deleted', { email: user.email }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.deleteUser'))
    }
  }

  return (
    <section className="users">
      <header className="users-header">
        <h2>{t('users.title')}</h2>
        <p className="users-note">{t('users.note')}</p>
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
      <form data-guard className="users-create" onSubmit={onCreate}>
        <label className="users-field">
          <span>{t('users.field.email')}</span>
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
          <span>{t('users.field.displayName')}</span>
          <input
            type="text"
            autoComplete="off"
            value={displayName}
            onChange={(event) => setDisplayName(event.target.value)}
          />
        </label>
        <SelectField
          layout="stacked"
          className="users-field"
          label={t('users.field.role')}
          value={role}
          onChange={(value) => setRole(value as Role)}
          options={ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))}
        />
        <label className="users-field">
          <span>{t('users.field.password')}</span>
          <input
            type="password"
            placeholder={t('users.password.placeholder')}
            autoComplete="new-password"
            required
            minLength={12}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </label>
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? t('users.adding') : t('users.add')}
        </button>
      </form>

      {users.length > USERS_PER_PAGE && (
        <div className="registry-toolbar">
          <NameSearch label={t('users.search')} />
        </div>
      )}

      <div className="table-scroll">
        <table className="users-table">
          <thead>
            <tr>
              <th scope="col">{t('admin.column.email')}</th>
              <th scope="col">{t('users.column.name')}</th>
              <th scope="col">{t('admin.column.role')}</th>
              <th scope="col">{t('admin.column.state')}</th>
              <th scope="col">{t('users.column.sees')}</th>
              <th scope="col">{t('admin.column.lastLogin')}</th>
              <th scope="col">
                <span className="visually-hidden">{t('admin.actions')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.map((user) => {
              // The API refuses these too; disabling them here just stops the
              // click that was always going to fail.
              const isSelf = user.id === principal?.user.id
              return (
                <tr key={user.id}>
                  <td>
                    <Link to={`/admin/users/${user.id}`}>{user.email}</Link>
                  </td>
                  <td>{user.display_name}</td>
                  <td>
                    <Select
                      label={t('users.roleOf', { email: user.email })}
                      value={user.role}
                      disabled={isSelf}
                      onChange={(value) => void change(user, { role: value as Role })}
                      options={ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))}
                    />
                  </td>
                  <td>
                    <span className={user.is_active ? 'user-state is-active' : 'user-state'}>
                      {user.is_active ? t('users.active') : t('users.inactive')}
                    </span>
                  </td>
                  <td>{narrowOf(user, t)}</td>
                  <td className="num">{user.last_login_at ? user.last_login_at.slice(0, 16).replace('T', ' ') : '—'}</td>
                  <td className="users-actions">
                    <button
                      type="button"
                      className="button"
                      disabled={isSelf}
                      onClick={() => void change(user, { is_active: !user.is_active })}
                    >
                      {user.is_active ? t('users.disable') : t('users.enable')}
                    </button>
                    <button type="button" className="button" disabled={isSelf} onClick={() => void remove(user)}>
                      {t('admin.delete')}
                    </button>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <Pager page={page} />
    </section>
  )
}
