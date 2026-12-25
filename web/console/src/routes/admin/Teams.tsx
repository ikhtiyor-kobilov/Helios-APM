import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { useAuth } from '../../auth/AuthProvider'
import { RequirePermission } from '../../auth/guards'
import {
  ApiError,
  createTeam,
  deleteTeam,
  getServices,
  getTeams,
  getUsers,
  setTeamMembers,
  setTeamServices,
} from '../../lib/api'
import type { AdminUser, ServiceSummary, Team } from '../../lib/api'
import { NameSearch, matchesName, useNameQuery } from '../../ui/NameSearch'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'

/*
 * Teams decide what a scoped account can see.
 *
 * Both editors send the whole set rather than a change, because that is what
 * the API takes: the list on screen is the list that will be stored, which is
 * also the only version of this a person can reason about while an incident is
 * running.
 */

/** A day is enough of a window to enumerate the services worth granting; the
 *  registry is the complete list and this is the one that has been active. */
function lastDay() {
  const to = new Date()
  const from = new Date(to.getTime() - 24 * 60 * 60 * 1000)
  return { from: from.toISOString(), to: to.toISOString() }
}

/** Below this many services, the chips can simply be read. */
const TEAM_FILTER_FROM = 12

export function Teams() {
  const t = useT()
  const [query] = useNameQuery()
  const confirm = useConfirm()
  const toast = useToast()
  const { can } = useAuth()
  const mayWrite = can('teams:write')
  // Who else could join is only for somebody who may read the accounts; asking
  // anyway refused the whole page to every viewer and editor.
  const mayReadUsers = can('users:read')
  const [teams, setTeams] = useState<Team[]>([])
  const [users, setUsers] = useState<AdminUser[]>([])
  const [services, setServices] = useState<ServiceSummary[]>([])
  const [error, setError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)

  const [loaded, setLoaded] = useState(false)
  const load = useCallback(async () => {
    try {
      const [teamList, userList] = await Promise.all([getTeams(), mayReadUsers ? getUsers() : null])
      setTeams(teamList.teams ?? [])
      setUsers(userList?.users ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.teams'))
    } finally {
      setLoaded(true)
    }
    try {
      const response = await getServices(lastDay())
      setServices(response.services ?? [])
    } catch {
      // A team can still be edited when the span store is unreachable; the
      // service picker just has nothing to offer.
      setServices([])
    }
  }, [mayReadUsers])

  useEffect(() => {
    void load()
  }, [load])

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await createTeam({ name, description: '' })
      setName('')
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.createTeam'))
    } finally {
      setBusy(false)
    }
  }

  async function toggleMember(team: Team, userID: number) {
    const current = (team.members ?? []).map((member) => member.user_id)
    const next = current.includes(userID)
      ? current.filter((id) => id !== userID)
      : [...current, userID]
    try {
      await setTeamMembers(team.id, next)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.membership'))
    }
  }

  async function toggleService(team: Team, service: string) {
    const current = team.services ?? []
    const next = current.some((ref) => ref.name === service)
      ? current.filter((ref) => ref.name !== service)
      : [...current, { name: service, environment: 'production' }]
    try {
      await setTeamServices(team.id, next)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.teamServices'))
    }
  }

  async function remove(team: Team) {
    const yes = await confirm({
      title: t('teams.delete.title', { team: team.name }),
      body: t('teams.delete.body'),
      confirmLabel: t('teams.delete.confirm'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteTeam(team.id)
      await load()
      toast.ok(t('teams.deleted', { team: team.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.deleteTeam'))
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('teams.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <RequirePermission permission="teams:write" fallback={<p className="admin-note">{t('admin.readOnly')}</p>}>
        <form data-guard className="admin-form" onSubmit={onCreate}>
          <input
            type="text"
            required
            placeholder={t('teams.name.placeholder')}
            aria-label={t('teams.name')}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          <button className="button button-primary" type="submit" disabled={busy}>
            {busy ? t('teams.creating') : t('teams.create')}
          </button>
        </form>
      </RequirePermission>

      {teams.length > 0 && services.length > TEAM_FILTER_FROM && (
        <div className="registry-toolbar">
          <NameSearch label={t('teams.search')} />
        </div>
      )}

      {teams.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('teams.empty')}
        </ListEmpty>
      ) : (
        teams.map((team) => (
          <section key={team.id} className="panel">
            <header className="panel-head">
              <div className="panel-titles">
                <h2 className="panel-title">{team.name}</h2>
                <p className="panel-subtitle">
                  {t('teams.summary', {
                    members: (team.members ?? []).length,
                    services: (team.services ?? []).length,
                  })}
                  <code>{team.slug}</code>
                </p>
              </div>
              <div className="panel-actions">
                <RequirePermission permission="teams:write">
                  <button type="button" className="button" onClick={() => void remove(team)}>
                    {t('admin.delete')}
                  </button>
                </RequirePermission>
              </div>
            </header>
            <div className="panel-body">
              <fieldset disabled={!mayWrite}>
                <legend className="admin-note">{t('teams.members')}</legend>
                {(mayReadUsers ? users : (team.members ?? []).map((member) => ({ id: member.user_id, email: member.email }))).map((user) => {
                  const member = (team.members ?? []).some((entry) => entry.user_id === user.id)
                  return (
                    <label key={user.id} className="admin-chip">
                      <input
                        type="checkbox"
                        checked={member}
                        aria-label={t('teams.memberOf', { email: user.email, team: team.name })}
                        onChange={() => void toggleMember(team, user.id)}
                      />{' '}
                      {user.email}
                    </label>
                  )
                })}
              </fieldset>

              <fieldset disabled={!mayWrite}>
                <legend className="admin-note">{t('teams.services')}</legend>
                {services.length === 0 ? (
                  <p className="admin-note">{t('teams.noServices')}</p>
                ) : (
                  <div className="team-chips">
                  {services.filter((service) => matchesName(query, service.name)).map((service) => {
                    const granted = (team.services ?? []).some((ref) => ref.name === service.name)
                    return (
                      <label key={service.name} className="admin-chip">
                        <input
                          type="checkbox"
                          checked={granted}
                          aria-label={t('teams.serviceVisible', {
                            service: service.name,
                            team: team.name,
                          })}
                          onChange={() => void toggleService(team, service.name)}
                        />{' '}
                        {service.name}
                      </label>
                    )
                  })}
                  </div>
                )}
              </fieldset>
            </div>
          </section>
        ))
      )}
    </div>
  )
}
