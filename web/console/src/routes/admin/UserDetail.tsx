import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useResource } from '../../hooks/useResource'
import { useT } from '../../i18n/I18nProvider'
import { ApiError, getAccessModel, getUserAccess, setUserAccess, signOutUser, updateUser } from '../../lib/api'
import type { Role, UserAccess } from '../../lib/api'
import { useConfirm } from '../../ui/Confirm'
import { SelectField } from '../../ui/Field'
import { EmptyState, ErrorState, Panel, Spinner } from '../../ui/primitives'
import { useToast } from '../../ui/Toast'
import './admin.css'

/*
 * One account: who they are, which applications they see, which sections they are
 * shown, and what all of that comes to today.
 *
 * The form holds the whole grant and saves it at once, because that is how it is
 * read: "these applications, without these sections". The list of what they can
 * see comes from the server after the save, so it is what the API will enforce and
 * not what the form supposes.
 */

const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

/** At least this many applications earn a filter box. */
const FILTER_FROM = 12

export function UserDetail() {
  const t = useT()
  const { id = '' } = useParams()
  const { can, principal } = useAuth()
  const toast = useToast()
  const confirm = useConfirm()
  const userId = Number(id)
  const editable = can('users:write')

  const loaded = useResource((signal) => getUserAccess(userId, signal), [userId], 0)
  const model = useResource((signal) => getAccessModel(signal), [], 0)

  const [access, setAccess] = useState<UserAccess | null>(null)
  const [mode, setMode] = useState<'all' | 'teams'>('all')
  const [applications, setApplications] = useState<string[]>([])
  const [denied, setDenied] = useState<string[]>([])
  const [filter, setFilter] = useState('')
  const [busy, setBusy] = useState(false)
  const [password, setPassword] = useState('')

  useEffect(() => {
    const data = loaded.data
    if (!data) return
    setAccess(data)
    setMode(data.scope_mode)
    setApplications(data.applications)
    setDenied(data.denied_sections)
  }, [loaded.data])

  const allApplications = useMemo(() => {
    // A grant for an application nobody reports under today is still a grant, and
    // unticking it should be possible.
    const known = new Set([...(model.data?.applications ?? []), ...applications])
    return [...known].sort()
  }, [model.data, applications])

  const shownApplications = allApplications.filter((name) => name.toLowerCase().includes(filter.toLowerCase()))

  if (loaded.error) {
    const missing = loaded.error instanceof ApiError && loaded.error.status === 404
    return missing ? <EmptyState title={t('userDetail.missing')} hint={<Link to="/admin/users">{t('userDetail.back')}</Link>} /> : <ErrorState error={loaded.error} onRetry={loaded.reload} />
  }
  if (!access) return <Spinner />

  const isSelf = access.user.id === principal?.user.id
  const dirty =
    mode !== access.scope_mode ||
    [...applications].sort().join('\n') !== [...access.applications].sort().join('\n') ||
    [...denied].sort().join('\n') !== [...access.denied_sections].sort().join('\n')

  const toggle = (list: string[], value: string) => (list.includes(value) ? list.filter((item) => item !== value) : [...list, value])

  async function save(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      setAccess(await setUserAccess(userId, { scope_mode: mode, applications, denied_sections: denied }))
      toast.ok(t('userDetail.saved'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.change'))
    } finally {
      setBusy(false)
    }
  }

  async function change(patch: { role?: Role; is_active?: boolean; password?: string }) {
    try {
      await updateUser(userId, patch)
      loaded.reload()
      toast.ok(t('userDetail.saved'))
      return true
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.change'))
      return false
    }
  }

  async function signOut() {
    const yes = await confirm({
      title: t('userDetail.signOut.title', { email: access!.user.email }),
      body: t('userDetail.signOut.body'),
      confirmLabel: t('userDetail.signOut'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await signOutUser(userId)
      loaded.reload()
      toast.ok(t('userDetail.signOut.done'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.change'))
    }
  }

  async function setNewPassword(event: FormEvent) {
    event.preventDefault()
    if (await change({ password })) setPassword('')
  }

  return (
    <div className="user-detail">
      <p className="user-detail-back">
        <Link to="/admin/users">{t('userDetail.back')}</Link>
      </p>
      <header className="user-detail-head">
        <h2>{access.user.display_name || access.user.email}</h2>
        <span className="cell-sub">{access.user.email}</span>
        <span className={access.user.is_active ? 'user-state is-active' : 'user-state'}>
          {access.user.is_active ? t('users.active') : t('users.inactive')}
        </span>
      </header>

      <Panel title={t('userDetail.account')}>
        <div className="user-detail-row">
          <SelectField
            label={t('users.field.role')}
            value={access.user.role}
            disabled={isSelf || !editable}
            onChange={(value) => void change({ role: value as Role })}
            options={ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))}
          />
          <button type="button" className="button" disabled={isSelf || !editable} onClick={() => void change({ is_active: !access.user.is_active })}>
            {access.user.is_active ? t('users.disable') : t('users.enable')}
          </button>
          <button type="button" className="button" disabled={isSelf || !editable} onClick={() => void signOut()}>
            {t('userDetail.signOut')} ({access.sessions})
          </button>
        </div>
        <form data-guard className="user-detail-row" onSubmit={setNewPassword}>
          <label className="users-field">
            <span>{t('userDetail.password')}</span>
            <input
              type="password"
              autoComplete="new-password"
              minLength={12}
              required
              disabled={isSelf || !editable}
              placeholder={t('users.password.placeholder')}
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
          </label>
          <button type="submit" className="button" disabled={isSelf || !editable}>
            {t('userDetail.password.set')}
          </button>
        </form>
        {access.teams.length > 0 && (
          <p className="admin-note">
            {t('userDetail.teams')}: {access.teams.join(', ')}
          </p>
        )}
        {isSelf && <p className="admin-note">{t('userDetail.self')}</p>}
      </Panel>

      {access.exempt && (
        <p className="problem-cause" role="note">
          {t('userDetail.exempt', { role: t(`role.${access.user.role}`) })}
        </p>
      )}

      <form data-guard onSubmit={save} className="user-detail-form">
        <fieldset disabled={!editable || access.exempt} className="user-detail-fieldset">
          <Panel title={t('userDetail.applications')} subtitle={t('userDetail.applications.hint')}>
            <div className="user-detail-modes" role="radiogroup" aria-label={t('userDetail.applications')}>
              <label>
                <input type="radio" name="scope" checked={mode === 'all'} onChange={() => setMode('all')} />
                {t('userDetail.mode.all')}
              </label>
              <label>
                <input type="radio" name="scope" checked={mode === 'teams'} onChange={() => setMode('teams')} />
                {t('userDetail.mode.some')}
              </label>
            </div>
            {mode === 'teams' &&
              (allApplications.length === 0 ? (
                <p className="admin-note">{t('userDetail.applications.none')}</p>
              ) : (
                <>
                  {allApplications.length >= FILTER_FROM && (
                    <input
                      type="search"
                      className="user-detail-filter"
                      aria-label={t('userDetail.applications.filter')}
                      placeholder={t('userDetail.applications.filter')}
                      value={filter}
                      onChange={(event) => setFilter(event.target.value)}
                    />
                  )}
                  <ul className="user-detail-checks">
                    {shownApplications.map((name) => (
                      <li key={name}>
                        <label>
                          <input type="checkbox" checked={applications.includes(name)} onChange={() => setApplications(toggle(applications, name))} />
                          {name}
                        </label>
                      </li>
                    ))}
                  </ul>
                </>
              ))}
          </Panel>

          <Panel title={t('userDetail.sections')} subtitle={t('userDetail.sections.hint')}>
            <ul className="user-detail-checks">
              {(model.data?.sections ?? []).map((section) => (
                <li key={section}>
                  <label>
                    <input type="checkbox" checked={!denied.includes(section)} onChange={() => setDenied(toggle(denied, section))} />
                    {t(`rbac.section.${section}`)}
                  </label>
                </li>
              ))}
            </ul>
          </Panel>
        </fieldset>

        {editable && !access.exempt && (
          <div className="user-detail-save">
            <button type="submit" className="button button-primary" disabled={!dirty || busy}>
              {t('userDetail.save')}
            </button>
            {dirty && <span className="admin-note">{t('userDetail.unsaved')}</span>}
          </div>
        )}
      </form>

      <Panel title={t('userDetail.result')} subtitle={t('userDetail.result.hint')}>
        {access.visible_services === null ? (
          <p>{t('userDetail.result.all')}</p>
        ) : access.visible_services.length === 0 ? (
          <p className="cell-bad">{t('userDetail.result.nothing')}</p>
        ) : (
          <ul className="user-detail-chips">
            {access.visible_services.map((service) => (
              <li key={service}>
                <code>{service}</code>
              </li>
            ))}
          </ul>
        )}
        <details className="user-detail-perms">
          <summary>{t('userDetail.permissions', { role: t(`role.${access.user.role}`), count: access.permissions.length })}</summary>
          <ul className="user-detail-chips">
            {access.permissions.map((permission) => (
              <li key={permission}>
                <code>{permission}</code>
              </li>
            ))}
          </ul>
        </details>
      </Panel>
    </div>
  )
}
