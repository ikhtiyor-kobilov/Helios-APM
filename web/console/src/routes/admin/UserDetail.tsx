import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useResource } from '../../hooks/useResource'
import { useT } from '../../i18n/I18nProvider'
import { ApiError, getAccessModel, getUserAccess, resetUserTOTP, setUserAccess, signOutUser, updateUser } from '../../lib/api'
import type { Role, UserAccess } from '../../lib/api'
import { useConfirm } from '../../ui/Confirm'
import { SelectField } from '../../ui/Field'
import { EmptyState, ErrorState, Panel, Spinner } from '../../ui/primitives'
import { useToast } from '../../ui/Toast'
import './admin.css'

import { formatRelative } from '../../lib/format'
import { groupPermissions } from './permissionGroups'
import { ROLES } from './RoleCards'
import { userState } from './usersFilter'
import { monogram } from '../../lib/monogram'
import './users.css'
/*
 * One account: who they are, which applications they see, which sections they are
 * shown, and what all of that comes to today.
 *
 * The form holds the whole grant and saves it at once, because that is how it is
 * read: "these applications, without these sections". The list of what they can
 * see comes from the server after the save, so it is what the API will enforce and
 * not what the form supposes.
 */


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
  const canNarrow = editable && !access.exempt
  const state = userState(access.user, Date.now())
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

  // For somebody who lost both the phone and the recovery codes: they sign in
  // with the password alone and set the second step up again.
  async function resetTwoStep() {
    const yes = await confirm({
      title: t('userDetail.twoStep.title', { email: access!.user.email }),
      body: t('userDetail.twoStep.body'),
      confirmLabel: t('userDetail.twoStep'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await resetUserTOTP(userId)
      toast.ok(t('userDetail.twoStep.done'))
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
      {/* Everything this account comes to, in one line of chips, before any
          control: role, state, how wide its view is, its teams and sessions. */}
      <header className="user-hero">
        <span className="person-avatar person-avatar-lg" aria-hidden="true">
          {monogram(access.user.display_name || access.user.email)}
        </span>
        <div className="user-hero-text">
          <h2>{access.user.display_name || access.user.email}</h2>
          <span className="cell-sub">{access.user.email}</span>
          <ul className="user-chips" aria-label={t('userDetail.summary')}>
            <li className="user-chip user-chip-role">{t(`role.${access.user.role}`)}</li>
            <li className={`user-state user-state-${state}`}>{t(`users.state.${state}`)}</li>
            <li className="user-chip">
              {access.exempt || access.scope_mode === 'all' ? t('userDetail.chip.allApps') : t('userDetail.chip.someApps', { count: access.applications.length })}
            </li>
            {!access.exempt && access.denied_sections.length > 0 && (
              <li className="user-chip user-chip-warn">{t('userDetail.chip.hidden', { count: access.denied_sections.length })}</li>
            )}
            {access.teams.length > 0 && <li className="user-chip">{t('userDetail.chip.teams', { teams: access.teams.join(', ') })}</li>}
            <li className="user-chip">{t('userDetail.chip.sessions', { count: access.sessions })}</li>
            <li className="user-chip">
              {access.user.last_login_at ? t('userDetail.chip.lastLogin', { when: formatRelative(access.user.last_login_at) }) : t('users.state.never')}
            </li>
          </ul>
        </div>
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
        {editable && !isSelf && (
          <div className="danger-zone">
            <div>
              <h3 className="danger-zone-title">{t('userDetail.danger')}</h3>
              <p className="admin-note">{t('userDetail.danger.hint')}</p>
            </div>
            <div className="danger-zone-actions">
              <button type="button" className="button" disabled={access.sessions === 0} onClick={() => void signOut()}>
                {t('userDetail.signOut')} ({access.sessions})
              </button>
              <button type="button" className="button" onClick={() => void resetTwoStep()}>
                {t('userDetail.twoStep')}
              </button>
              <button type="button" className="button button-danger" onClick={() => void change({ is_active: !access.user.is_active })}>
                {access.user.is_active ? t('users.disable') : t('users.enable')}
              </button>
            </div>
          </div>
        )}
      </Panel>

      {access.exempt && (
        <p className="problem-cause" role="note">
          {t('userDetail.exempt', { role: t(`role.${access.user.role}`) })}
        </p>
      )}

      <form data-guard onSubmit={save} className="user-detail-form">
          <Panel title={t('userDetail.applications')} subtitle={t('userDetail.applications.hint')}>
            <fieldset disabled={!canNarrow} className="user-detail-fieldset">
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
            </fieldset>
          </Panel>

          <Panel title={t('userDetail.sections')} subtitle={t('userDetail.sections.hint')}>
            <fieldset disabled={!canNarrow} className="user-detail-fieldset">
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
            </fieldset>
          </Panel>

        {canNarrow && (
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
        <h3 className="admin-fields-title">{t('userDetail.result.sections')}</h3>
        <ul className="section-sight">
          {(model.data?.sections ?? []).map((section) => {
            const seen = access.exempt || !access.denied_sections.includes(section)
            return (
              <li key={section} className={seen ? 'is-seen' : 'is-hidden'}>
                <span aria-hidden="true">{seen ? '✓' : '✕'}</span> {t(`rbac.section.${section}`)}
                <span className="visually-hidden">{seen ? t('userDetail.seen') : t('userDetail.notSeen')}</span>
              </li>
            )
          })}
        </ul>
        <details className="user-detail-perms" open>
          <summary>{t('userDetail.permissions', { role: t(`role.${access.user.role}`), count: access.permissions.length })}</summary>
          <table className="perm-grid">
            <tbody>
              {groupPermissions(model.data?.permissions ?? access.permissions, access.permissions).map((area) => (
                <tr key={area.area}>
                  <th scope="row">{area.area}</th>
                  <td>
                    {area.actions.map((item) => (
                      <span key={item.action} className={item.granted ? 'perm perm-yes' : 'perm perm-no'}>
                        <span aria-hidden="true">{item.granted ? '✓' : '✕'}</span> {item.action}
                        <span className="visually-hidden">{item.granted ? t('userDetail.granted') : t('userDetail.notGranted')}</span>
                      </span>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </details>
      </Panel>
    </div>
  )
}
