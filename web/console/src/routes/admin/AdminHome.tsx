import { Link } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useI18n } from '../../i18n/I18nProvider'
import { ApiError, signOutIdleSessions } from '../../lib/api'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'
import { formatRelative } from '../../lib/format'
import { Spinner, Stat, StatusDot } from '../../ui/primitives'
import { useAdminOverview } from './AdminLayout'
import { setupSteps, systemSigns } from './overview'
import { securityChecks } from './security'
import './admin.css'

/*
 * The control page: how the instance stands, and what wants an administrator's
 * attention, before any of the screens that change it.
 *
 * The lists come from AdminLayout, which reads each only with the permission
 * for it; one that cannot be read is left out rather than taking the page
 * with it — an editor with no users:read still has the rest to look at.
 *
 * Every number is a way in: a count of teams that cannot be clicked is a
 * count somebody then has to find the page for.
 */

export function AdminHome() {
  const { t } = useI18n()
  const { can } = useAuth()
  const confirm = useConfirm()
  const toast = useToast()
  const context = useAdminOverview()
  const data = context?.overview.data
  if (!context || !data) return <Spinner />
  const alerts = context.alerts

  const active = data.users?.filter((user) => user.is_active) ?? []
  const narrowed = active.filter((user) => user.scope_mode === 'teams' || (user.denied_sections?.length ?? 0) > 0)
  const live = data.registry?.filter((entry) => !entry.retired_at) ?? null
  const steps = setupSteps(data)
  const done = steps?.filter((step) => step.done).length ?? 0
  const signs = systemSigns(data.system, data.agents)
  const security = securityChecks(data.security, data.keys, Date.now())

  async function signOutIdle() {
    const yes = await confirm({
      title: t('adminHome.security.signOut.title', { count: data?.security?.sessions.idle ?? 0 }),
      body: t('adminHome.security.signOut.body'),
      confirmLabel: t('adminHome.security.signOut'),
    })
    if (!yes) return
    try {
      const { signed_out } = await signOutIdleSessions()
      toast.ok(t('adminHome.security.signOut.done', { count: signed_out }))
      context?.overview.reload()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('adminHome.security.signOut.failed'))
    }
  }

  const stats: { to: string; label: string; value: number; hint?: string }[] = []
  if (data.users) stats.push({ to: '/admin/users', label: t('adminHome.people'), value: active.length, hint: t('adminHome.people.hint', { count: narrowed.length }) })
  if (data.teams) stats.push({ to: '/admin/teams', label: t('admin.tab.teams'), value: data.teams.length })
  if (data.keys) stats.push({ to: '/admin/keys', label: t('admin.tab.keys'), value: data.keys.length })
  if (live) stats.push({ to: '/admin/registry', label: t('admin.tab.registry'), value: live.length })
  if (data.channels) stats.push({ to: '/admin/channels', label: t('admin.tab.channels'), value: data.channels.length })

  return (
    <div className="admin-home">
      <div className="stat-row">
        {stats.map((stat) => (
          <Link key={stat.to} to={stat.to} className="stat-link">
            <Stat label={stat.label} value={stat.value} hint={stat.hint} />
          </Link>
        ))}
      </div>

      {/* Gone once every step is done: a finished checklist is noise. */}
      {steps && done < steps.length && (
        <section className="admin-panel setup-panel" aria-labelledby="setup-title">
          <header className="setup-head">
            <h2 id="setup-title" className="account-page-heading">{t('adminHome.setup')}</h2>
            <span className="setup-count num">{t('adminHome.setup.count', { done, total: steps.length })}</span>
          </header>
          <div className="setup-progress" role="progressbar" aria-valuemin={0} aria-valuemax={steps.length} aria-valuenow={done} aria-labelledby="setup-title">
            <span style={{ width: `${(done / steps.length) * 100}%` }} />
          </div>
          <ol className="setup-steps">
            {steps.map((step) => (
              <li key={step.key} className={step.done ? 'setup-step setup-step-done' : 'setup-step'}>
                <span className="setup-mark" aria-hidden="true">{step.done ? '✓' : ''}</span>
                {step.done ? (
                  <span>{t(`adminHome.setup.${step.key}`)}</span>
                ) : (
                  <Link to={step.to}>{t(`adminHome.setup.${step.key}`)}</Link>
                )}
                <span className="visually-hidden">{step.done ? t('adminHome.setup.done') : t('adminHome.setup.todo')}</span>
              </li>
            ))}
          </ol>
        </section>
      )}

      <div className="admin-home-grid">
        <section className="admin-panel" aria-labelledby="attention-title">
          <h2 id="attention-title" className="account-page-heading">{t('adminHome.attention')}</h2>
          {alerts.length === 0 ? (
            <p className="admin-note">✓ {t('adminHome.attention.none')}</p>
          ) : (
            <ul className="admin-attention">
              {alerts.map((alert) => (
                <li key={alert.key} className={`attention-item attention-${alert.level}`}>
                  <StatusDot health={alert.level === 'warn' ? 'warn' : 'idle'} title={t(`adminHome.level.${alert.level}`)} />
                  <span className="attention-text">{t(`adminHome.attention.${alert.key}`, { count: alert.count })}</span>
                  <Link className="button attention-go" to={alert.to}>
                    {t('adminHome.attention.open')}
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </section>

        {security.length > 0 && (
          <section className="admin-panel" aria-labelledby="security-title">
            <h2 id="security-title" className="account-page-heading">{t('adminHome.security')}</h2>
            <ul className="system-signs">
              {security.map((check) => (
                <li key={check.key}>
                  <StatusDot health={check.ok ? 'ok' : 'warn'} title={t(check.ok ? 'adminHome.security.ok' : 'adminHome.level.warn')} />
                  <Link to={check.to}>{t(`adminHome.security.${check.key}.${check.ok ? 'ok' : 'bad'}`, check.params)}</Link>
                  {check.key === 'sessions' && !check.ok && can('users:write') && (
                    <button type="button" className="button attention-go" onClick={() => void signOutIdle()}>
                      {t('adminHome.security.signOut')}
                    </button>
                  )}
                </li>
              ))}
            </ul>
          </section>
        )}

        {signs.length > 0 && (
          <section className="admin-panel" aria-labelledby="system-title">
            <h2 id="system-title" className="account-page-heading">{t('adminHome.system')}</h2>
            <ul className="system-signs">
              {signs.map((sign) => (
                <li key={sign.key}>
                  <StatusDot health={sign.health} decorative />
                  <Link to={sign.to}>{t(`adminHome.system.${sign.key}.${sign.health === 'ok' ? 'ok' : 'bad'}`, sign.params)}</Link>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>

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
