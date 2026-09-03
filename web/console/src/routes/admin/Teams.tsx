import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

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
import './admin.css'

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

export function Teams() {
  const [teams, setTeams] = useState<Team[]>([])
  const [users, setUsers] = useState<AdminUser[]>([])
  const [services, setServices] = useState<ServiceSummary[]>([])
  const [error, setError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      const [teamList, userList] = await Promise.all([getTeams(), getUsers()])
      setTeams(teamList.teams ?? [])
      setUsers(userList.users)
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The teams could not be read.')
    }
    try {
      const response = await getServices(lastDay())
      setServices(response.services ?? [])
    } catch {
      // A team can still be edited when the span store is unreachable; the
      // service picker just has nothing to offer.
      setServices([])
    }
  }, [])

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
      setError(failure instanceof ApiError ? failure.message : 'The team could not be created.')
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
      setError(failure instanceof ApiError ? failure.message : 'The membership could not be changed.')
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
      setError(failure instanceof ApiError ? failure.message : 'The services could not be changed.')
    }
  }

  async function remove(team: Team) {
    if (!window.confirm(`Delete ${team.name}? Members lose the visibility it granted.`)) return
    try {
      await deleteTeam(team.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The team could not be deleted.')
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        A team grants visibility, never permissions. An account whose scope is
        set to teams sees the services its teams are given here and nothing else.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <form className="admin-form" onSubmit={onCreate}>
        <input
          type="text"
          required
          placeholder="team name"
          aria-label="Team name"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Creating…' : 'Create team'}
        </button>
      </form>

      {teams.length === 0 ? (
        <p className="admin-empty">No teams yet. Everyone sees everything until one exists.</p>
      ) : (
        teams.map((team) => (
          <section key={team.id} className="panel">
            <header className="panel-head">
              <div className="panel-titles">
                <h2 className="panel-title">{team.name}</h2>
                <p className="panel-subtitle">
                  {(team.members ?? []).length} members · {(team.services ?? []).length} services ·{' '}
                  <code>{team.slug}</code>
                </p>
              </div>
              <div className="panel-actions">
                <button type="button" className="button" onClick={() => void remove(team)}>
                  Delete
                </button>
              </div>
            </header>
            <div className="panel-body">
              <fieldset>
                <legend className="admin-note">Members</legend>
                {users.map((user) => {
                  const member = (team.members ?? []).some((entry) => entry.user_id === user.id)
                  return (
                    <label key={user.id} className="admin-chip">
                      <input
                        type="checkbox"
                        checked={member}
                        aria-label={`${user.email} in ${team.name}`}
                        onChange={() => void toggleMember(team, user.id)}
                      />{' '}
                      {user.email}
                    </label>
                  )
                })}
              </fieldset>

              <fieldset>
                <legend className="admin-note">Services this team may see</legend>
                {services.length === 0 ? (
                  <p className="admin-note">No services have reported in the last day.</p>
                ) : (
                  services.map((service) => {
                    const granted = (team.services ?? []).some((ref) => ref.name === service.name)
                    return (
                      <label key={service.name} className="admin-chip">
                        <input
                          type="checkbox"
                          checked={granted}
                          aria-label={`${service.name} visible to ${team.name}`}
                          onChange={() => void toggleService(team, service.name)}
                        />{' '}
                        {service.name}
                      </label>
                    )
                  })
                )}
              </fieldset>
            </div>
          </section>
        ))
      )}
    </div>
  )
}
