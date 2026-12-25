import { useCallback, useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useT } from '../../i18n/I18nProvider'
import { ApiError, createUser, deleteUser, getUsers, updateUser } from '../../lib/api'
import type { AdminUser, Role } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { useConfirm } from '../../ui/Confirm'
import { NameSearch, useFilteredPage } from '../../ui/NameSearch'
import { Pager } from '../../ui/Pager'
import { useSort } from '../../ui/useSort'
import { Select } from '../../ui/Select'
import { Sheet } from '../../ui/Sheet'
import { useToast } from '../../ui/Toast'
import { ROLES, RoleCards } from './RoleCards'
import { filterUsers, userState } from './usersFilter'
import { monogram } from '../../lib/monogram'
import type { UserState } from './usersFilter'
import './users.css'

/*
 * The people on this instance. What one of them may see is on their own page
 * (UserDetail), one click from their name.
 *
 * The list is the page: the add form waits in a sheet behind "Add user", the
 * filters say who to look at (a role, the accounts nobody has used in a
 * quarter), and a selection acts on many at once — offboarding a team is not
 * twelve rows of the same two clicks. Disabling is undone from its toast
 * rather than asked about first; deleting, which cannot be undone, is asked.
 */

const USERS_PER_PAGE = 25
const STATES: UserState[] = ['active', 'dormant', 'never', 'inactive']

/** What this account is narrowed to, in a word. */
function narrowOf(user: AdminUser, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (user.role === 'admin' || user.role === 'owner') return t('users.sees.everything')
  const denied = user.denied_sections?.length ?? 0
  const scope = user.scope_mode === 'teams' ? t('users.sees.some') : t('users.sees.everything')
  return denied > 0 ? t('users.sees.without', { scope, count: denied }) : scope
}

function AddUser({ onAdded, onClose }: { onAdded: () => Promise<void>; onClose: () => void }) {
  const t = useT()
  const toast = useToast()
  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await createUser({ email, display_name: displayName || email, role, password })
      await onAdded()
      toast.ok(t('users.added', { email }))
      onClose()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.createUser'))
    } finally {
      setBusy(false)
    }
  }

  // Every control carries a visible label: a placeholder is gone the moment
  // somebody types and half the screen readers never announce it.
  return (
    <Sheet title={t('users.add')} description={t('users.add.hint')} onClose={onClose}>
      <form data-guard className="sheet-form" onSubmit={onCreate}>
        {error && (
          <p className="users-error" role="alert">
            {error}
          </p>
        )}
        <label className="users-field">
          <span>{t('users.field.email')}</span>
          <input type="email" placeholder="sre@example.com" autoComplete="off" required value={email} onChange={(event) => setEmail(event.target.value)} />
        </label>
        <label className="users-field">
          <span>{t('users.field.displayName')}</span>
          <input type="text" autoComplete="off" value={displayName} onChange={(event) => setDisplayName(event.target.value)} />
        </label>
        <RoleCards value={role} onChange={setRole} />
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
        <div className="sheet-actions">
          <button type="button" className="button" onClick={onClose}>
            {t('common.cancel')}
          </button>
          <button className="button button-primary" type="submit" disabled={busy}>
            {busy ? t('users.adding') : t('users.add')}
          </button>
        </div>
      </form>
    </Sheet>
  )
}

export function Users() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const { principal } = useAuth()
  const [params, setParams] = useSearchParams()
  const [users, setUsers] = useState<AdminUser[]>([])
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const [selected, setSelected] = useState<ReadonlySet<number>>(new Set())

  const filter = { role: (params.get('role') ?? '') as Role | '', state: (params.get('state') ?? '') as UserState | '' }
  const now = Date.now()
  const narrowed = useMemo(() => filterUsers(users, filter, now), [users, filter.role, filter.state])
  const { sorted, header } = useSort(narrowed, {
    person: { compare: (a, b) => (a.display_name || a.email).localeCompare(b.display_name || b.email) },
    role: { compare: (a, b) => a.role.localeCompare(b.role) },
    lastLogin: { compare: (a, b) => Date.parse(a.last_login_at ?? '0') - Date.parse(b.last_login_at ?? '0'), numeric: true },
  })
  const { shown, page } = useFilteredPage(sorted, (user) => [user.email, user.display_name], USERS_PER_PAGE)
  const selfId = principal?.user.id

  const setFilter = (key: 'role' | 'state', value: string) =>
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        next.delete('page')
        return next
      },
      { replace: true },
    )

  const load = useCallback(async () => {
    try {
      const response = await getUsers()
      setUsers(response.users)
      setLoaded(true)
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.users'))
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // A selection only holds rows still on the list.
  useEffect(() => {
    setSelected((current) => new Set([...current].filter((id) => users.some((user) => user.id === id))))
  }, [users])

  async function apply(targets: AdminUser[], patch: { role?: Role; is_active?: boolean }, undo?: (user: AdminUser) => { role?: Role; is_active?: boolean }) {
    let failed = 0
    for (const user of targets) {
      try {
        await updateUser(user.id, patch)
      } catch (failure) {
        failed += 1
        toast.error(failure instanceof ApiError ? `${user.email}: ${failure.message}` : t('admin.error.change'))
      }
    }
    await load()
    const done = targets.length - failed
    if (done === 0) return
    const message = patch.is_active === false ? t('users.disabled', { count: done }) : patch.is_active ? t('users.enabled', { count: done }) : t('users.changed', { count: done })
    toast.ok(
      message,
      undo
        ? {
            label: t('common.undo'),
            run: () => {
              void (async () => {
                for (const user of targets) await updateUser(user.id, undo(user)).catch(() => undefined)
                await load()
              })()
            },
          }
        : undefined,
    )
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

  const choosable = shown.filter((user) => user.id !== selfId)
  const allChosen = choosable.length > 0 && choosable.every((user) => selected.has(user.id))
  const chosen = users.filter((user) => selected.has(user.id))
  const toggle = (id: number) =>
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  return (
    <section className="users">
      <header className="users-header">
        {/* The heading is the admin layout's, as on every admin screen. */}
        <p className="users-note">{t('users.note')}</p>
        <button type="button" className="button button-primary" onClick={() => setAdding(true)}>
          <span aria-hidden="true">+ </span>
          {t('users.add')}
        </button>
      </header>

      {error && (
        <p className="users-error" role="alert">
          {error}
        </p>
      )}

      <div className="users-filters">
        <NameSearch label={t('users.search')} />
        <div className="filter-chips" role="group" aria-label={t('users.filter.role')}>
          {(['', ...ROLES] as const).map((role) => (
            <button key={role || 'all'} type="button" className="button chip" aria-pressed={filter.role === role} onClick={() => setFilter('role', role)}>
              {role ? t(`role.${role}`) : t('users.filter.allRoles')}
            </button>
          ))}
        </div>
        <div className="filter-chips" role="group" aria-label={t('users.filter.state')}>
          {(['', ...STATES] as const).map((state) => (
            <button key={state || 'all'} type="button" className="button chip" aria-pressed={filter.state === state} onClick={() => setFilter('state', state)}>
              {state ? t(`users.state.${state}`) : t('users.filter.anyState')}
            </button>
          ))}
        </div>
      </div>

      {chosen.length > 0 && (
        <div className="bulk-bar" role="region" aria-label={t('users.bulk.label')}>
          <span>{t('users.bulk.count', { count: chosen.length })}</span>
          <Select
            label={t('users.bulk.role')}
            value=""
            onChange={(value) => {
              const before = new Map(chosen.map((user) => [user.id, user.role]))
              void apply(chosen, { role: value as Role }, (user) => ({ role: before.get(user.id) }))
            }}
            options={[{ value: '', label: t('users.bulk.role') }, ...ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))]}
          />
          <button type="button" className="button" onClick={() => void apply(chosen, { is_active: false }, () => ({ is_active: true }))}>
            {t('users.disable')}
          </button>
          <button type="button" className="button" onClick={() => void apply(chosen, { is_active: true }, () => ({ is_active: false }))}>
            {t('users.enable')}
          </button>
          <button type="button" className="button" onClick={() => setSelected(new Set())}>
            {t('users.bulk.clear')}
          </button>
        </div>
      )}

      <div className="table-scroll">
        <table className="users-table">
          <thead>
            <tr>
              <th scope="col" className="users-check">
                <input
                  type="checkbox"
                  aria-label={t('users.bulk.all')}
                  checked={allChosen}
                  disabled={choosable.length === 0}
                  onChange={() => setSelected(allChosen ? new Set() : new Set(choosable.map((user) => user.id)))}
                />
              </th>
              {header('person', t('users.column.person'))}
              {header('role', t('admin.column.role'))}
              <th scope="col">{t('admin.column.state')}</th>
              <th scope="col">{t('users.column.sees')}</th>
              {header('lastLogin', t('admin.column.lastLogin'))}
              <th scope="col">
                <span className="visually-hidden">{t('admin.actions')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.length === 0 && (
              <tr>
                <td colSpan={7} className="users-empty">
                  {users.length === 0 ? (loaded || error ? t('users.empty') : t('common.loading')) : t('users.empty.filtered')}
                </td>
              </tr>
            )}
            {shown.map((user) => {
              // The API refuses these too; disabling them here just stops the
              // click that was always going to fail.
              const isSelf = user.id === selfId
              const state = userState(user, now)
              return (
                <tr key={user.id} className={selected.has(user.id) ? 'is-selected' : undefined}>
                  <td className="users-check">
                    <input
                      type="checkbox"
                      aria-label={t('users.bulk.pick', { email: user.email })}
                      checked={selected.has(user.id)}
                      disabled={isSelf}
                      onChange={() => toggle(user.id)}
                    />
                  </td>
                  <td>
                    <div className="person">
                      <span className="person-avatar" aria-hidden="true">
                        {monogram(user.display_name || user.email)}
                      </span>
                      <span className="person-text">
                        <Link to={`/admin/users/${user.id}`}>{user.display_name || user.email}</Link>
                        <span className="person-email">{user.email}</span>
                      </span>
                    </div>
                  </td>
                  <td data-label={t('admin.column.role')}>
                    <Select
                      label={t('users.roleOf', { email: user.email })}
                      value={user.role}
                      disabled={isSelf}
                      onChange={(value) => void apply([user], { role: value as Role }, () => ({ role: user.role }))}
                      options={ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))}
                    />
                  </td>
                  <td data-label={t('admin.column.state')}>
                    <span className={`user-state user-state-${state}`}>{t(`users.state.${state}`)}</span>
                  </td>
                  <td data-label={t('users.column.sees')}>{narrowOf(user, t)}</td>
                  <td className="num" data-label={t('admin.column.lastLogin')} title={user.last_login_at ?? undefined}>
                    {user.last_login_at ? formatRelative(user.last_login_at) : '—'}
                  </td>
                  <td className="users-actions">
                    <button
                      type="button"
                      className="button"
                      disabled={isSelf}
                      onClick={() => void apply([user], { is_active: !user.is_active }, () => ({ is_active: user.is_active }))}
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
      {adding && <AddUser onAdded={load} onClose={() => setAdding(false)} />}
    </section>
  )
}
