import { useMemo } from 'react'
import { Link } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useResource } from '../../hooks/useResource'
import { useT } from '../../i18n/I18nProvider'
import {
  getApiKeys,
  getAudit,
  getChannels,
  getInvitations,
  getRegistry,
  getTeams,
  getUsers,
} from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { Spinner, Stat } from '../../ui/primitives'
import { attention } from './attention'
import './admin.css'

/*
 * The control page: how the instance stands, and what wants an administrator's
 * attention, before any of the screens that change it.
 *
 * Each list is read only with the permission for it, and one that cannot be read
 * is left out rather than taking the page with it: an editor with no users:read
 * still has the rest to look at.
 */

export function AdminHome() {
  const t = useT()
  const { can } = useAuth()

  const loaded = useResource(
    async (signal) => {
      const read = <T,>(permission: string, get: () => Promise<T>) => (can(permission) ? get().catch(() => null) : Promise.resolve(null))
      const [users, invitations, teams, keys, registry, channels, audit] = await Promise.all([
        read('users:read', () => getUsers(signal)),
        read('users:read', () => getInvitations(signal)),
        read('teams:read', () => getTeams(signal)),
        read('apikeys:read', () => getApiKeys(signal)),
        read('services:read', () => getRegistry({ signal })),
        read('channels:read', () => getChannels(signal)),
        read('audit:read', () => getAudit({ limit: 8 }, signal)),
      ])
      return {
        users: users?.users ?? null,
        invitations: invitations?.invitations ?? null,
        teams: teams?.teams ?? null,
        keys: keys?.api_keys ?? null,
        registry: registry?.services ?? null,
        channels: channels?.channels ?? null,
        audit: audit?.entries ?? null,
      }
    },
    [can],
    0,
  )

  const data = loaded.data
  const alerts = useMemo(
    () =>
      data
        ? attention(
            {
              users: data.users,
              invitations: data.invitations,
              keys: data.keys,
              registry: data.registry,
              channels: data.channels,
            },
            Date.now(),
          )
        : [],
    [data],
  )

  if (!data) return <Spinner />

  const active = data.users?.filter((user) => user.is_active) ?? []
  const narrowed = active.filter((user) => user.scope_mode === 'teams' || (user.denied_sections?.length ?? 0) > 0)
  const live = data.registry?.filter((entry) => !entry.retired_at) ?? null

  return (
    <div className="admin-home">
      <div className="stat-row">
        {data.users && <Stat label={t('adminHome.people')} value={active.length} hint={t('adminHome.people.hint', { count: narrowed.length })} />}
        {data.teams && <Stat label={t('admin.tab.teams')} value={data.teams.length} />}
        {data.keys && <Stat label={t('admin.tab.keys')} value={data.keys.length} />}
        {live && <Stat label={t('admin.tab.registry')} value={live.length} />}
        {data.channels && <Stat label={t('admin.tab.channels')} value={data.channels.length} />}
      </div>

      <section className="admin-panel">
        <h2 className="account-page-heading">{t('adminHome.attention')}</h2>
        {alerts.length === 0 ? (
          <p className="admin-note">{t('adminHome.attention.none')}</p>
        ) : (
          <ul className="admin-attention">
            {alerts.map((alert) => (
              <li key={alert.key}>
                <Link to={alert.to}>{t(`adminHome.attention.${alert.key}`, { count: alert.count })}</Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      {data.audit && (
        <section className="admin-panel">
          <h2 className="account-page-heading">{t('adminHome.recent')}</h2>
          {data.audit.length === 0 ? (
            <p className="admin-note">{t('adminHome.recent.none')}</p>
          ) : (
            <ul className="admin-recent">
              {data.audit.map((entry, index) => (
                <li key={`${entry.occurred_at}-${index}`}>
                  <span className="cell-sub">{formatRelative(entry.occurred_at)}</span>
                  <span>{entry.actor}</span>
                  <code>{entry.action}</code>
                  {entry.status_code >= 400 && <span className="cell-bad">{entry.status_code}</span>}
                </li>
              ))}
            </ul>
          )}
          <Link to="/admin/audit">{t('adminHome.recent.all')}</Link>
        </section>
      )}
    </div>
  )
}
