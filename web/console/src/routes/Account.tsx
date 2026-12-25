import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, changePassword, getSessions, revokeOtherSessions, revokeSession } from '../lib/api'
import type { SessionSummary } from '../lib/api'
import { formatRelative } from '../lib/format'
import { useAuth } from '../auth/AuthProvider'
import { AppearancePreferences, NotificationPreferences, WorkspacePreferences } from './AccountPreferences'
import { DesktopNotifications } from './DesktopNotifications'
import { ShortcutList } from '../shell/Shortcuts'
import { Sections } from '../ui/Sections'
import { TwoStep } from './TwoStep'
import { useFieldTarget } from '../ui/useFieldTarget'
import '../shell/shortcuts.css'
import { useT } from '../i18n/I18nProvider'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import { useSort } from '../ui/useSort'
import './admin/admin.css'

/*
 * The signed-in person's own account: their password and where they are
 * signed in.
 *
 * It is not under /admin because nothing here needs a permission — every
 * account can change its own password and end its own sessions, and an
 * editor would otherwise have no way to do either. An API key has neither a
 * password nor sessions, so the page says so instead of drawing two forms
 * that would only ever be refused.
 */

// The server's rule, repeated so the form can say so before a round trip.
// The server still decides: this only saves somebody a refusal.
const MIN_PASSWORD_LENGTH = 12

export function Account() {
  const t = useT()
  useFieldTarget()
  const { principal } = useAuth()

  const isUser = principal?.auth_enabled === true && principal.user.kind === 'user'

  // Four questions, one tab each: how the console looks, where it opens,
  // what may interrupt, and who is signed in as me. One long column of all
  // of them put the password form three screens below the language.
  return (
    <section className="admin">
      <header className="admin-head">
        <h1 className="page-title">{t('accountPage.title')}</h1>
        <p className="admin-lede">{t('accountPage.lede')}</p>
      </header>
      {isUser ? (
        <div className="admin-surface account-surface">
          <Sections
            label={t('accountPage.title')}
            sections={[
              { id: 'appearance', label: t('accountPage.tab.appearance'), content: <AppearancePreferences /> },
              { id: 'workspace', label: t('accountPage.tab.workspace'), content: <WorkspacePreferences /> },
              {
                id: 'notifications',
                label: t('accountPage.tab.notifications'),
                content: (
                  <div className="pref-stack">
                    <DesktopNotifications />
                    <NotificationPreferences />
                  </div>
                ),
              },
              {
                id: 'security',
                label: t('accountPage.tab.security'),
                content: (
                  <div className="pref-stack">
                    <PasswordForm />
                    <TwoStep />
                    <Sessions />
                  </div>
                ),
              },
              {
                id: 'keys',
                label: t('accountPage.tab.keys'),
                content: (
                  <section className="pref-group">
                    <h2 className="account-page-heading">{t('keys.title')}</h2>
                    <ShortcutList />
                  </section>
                ),
              },
            ]}
          />
        </div>
      ) : (
        <p className="admin-empty">{t('accountPage.notAUser')}</p>
      )}
    </section>
  )
}

function PasswordForm() {
  const t = useT()
  const { refresh } = useAuth()
  const toast = useToast()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    if (next.length < MIN_PASSWORD_LENGTH) {
      setError(t('accountPage.password.tooShort'))
      return
    }
    if (next !== repeat) {
      setError(t('accountPage.password.mismatch'))
      return
    }
    setBusy(true)
    try {
      await changePassword({ current_password: current, new_password: next })
      setCurrent('')
      setNext('')
      setRepeat('')
      setError(null)
      toast.ok(t('accountPage.password.changed'))
      // The other sessions were ended by the server; the list below should
      // say so without a reload.
      window.dispatchEvent(new CustomEvent(SESSIONS_CHANGED))
      // And so should the reminder that this was still the first password.
      void refresh()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('accountPage.password.error'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="admin-panel">
      <h2 className="account-page-heading">{t('accountPage.password.title')}</h2>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      <form data-guard className="admin-form password-form" onSubmit={onSubmit}>
        <label className="field field-stacked">
          <span className="field-label">{t('accountPage.password.current')}</span>
          <input
            type="password"
            required
            autoComplete="current-password"
            value={current}
            onChange={(event) => setCurrent(event.target.value)}
          />
        </label>
        <label className="field field-stacked">
          <span className="field-label">{t('accountPage.password.new')}</span>
          <input
            type="password"
            required
            autoComplete="new-password"
            value={next}
            onChange={(event) => setNext(event.target.value)}
          />
        </label>
        <label className="field field-stacked">
          <span className="field-label">{t('accountPage.password.repeat')}</span>
          <input
            type="password"
            required
            autoComplete="new-password"
            value={repeat}
            onChange={(event) => setRepeat(event.target.value)}
          />
        </label>
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? t('accountPage.password.saving') : t('accountPage.password.save')}
        </button>
      </form>
      <p className="admin-note">{t('accountPage.password.note')}</p>
    </div>
  )
}

const SESSIONS_CHANGED = 'sirius:sessions-changed'
const SESSIONS_SHOWN = 10

function Sessions() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const [sessions, setSessions] = useState<SessionSummary[]>([])
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      const response = await getSessions()
      setSessions(response.sessions ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('accountPage.sessions.error'))
    }
  }, [])

  useEffect(() => {
    void load()
    const reload = () => void load()
    window.addEventListener(SESSIONS_CHANGED, reload)
    return () => window.removeEventListener(SESSIONS_CHANGED, reload)
  }, [load])

  const others = sessions.filter((session) => !session.current)
  // Sixty-four rows pushed the button that ends them a long scroll down;
  // the first few and this one, then the rest on asking.
  const [all, setAll] = useState(false)
  const { sorted, header } = useSort(sessions, {
    ip: { compare: (a, b) => a.ip.localeCompare(b.ip) },
    signedIn: { compare: (a, b) => Date.parse(a.created_at) - Date.parse(b.created_at), numeric: true },
    lastSeen: { compare: (a, b) => Date.parse(a.last_seen_at) - Date.parse(b.last_seen_at), numeric: true },
  })
  const shown = all ? sorted : sorted.filter((session, i) => session.current || i < SESSIONS_SHOWN)

  async function revokeOthers() {
    const yes = await confirm({
      title: t('accountPage.sessions.others.title'),
      body: t('accountPage.sessions.others.body', { count: others.length }),
      confirmLabel: t('accountPage.sessions.others'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await revokeOtherSessions()
      await load()
      toast.ok(t('accountPage.sessions.others.done'))
    } catch (failure) {
      await load()
      toast.error(failure instanceof ApiError ? failure.message : t('accountPage.sessions.error'))
    }
  }

  async function revoke(session: SessionSummary) {
    const yes = await confirm({
      title: t('accountPage.sessions.revoke.title'),
      body: t('accountPage.sessions.revoke.body', { device: describeAgent(session.user_agent) }),
      confirmLabel: t('accountPage.sessions.revoke'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await revokeSession(session.id)
      await load()
      toast.ok(t('accountPage.sessions.revoked'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('accountPage.sessions.error'))
    }
  }

  return (
    <div className="admin-panel">
      <h2 className="account-page-heading">{t('accountPage.sessions.title')}</h2>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      {sessions.length === 0 ? (
        <p className="admin-empty">{t('accountPage.sessions.empty')}</p>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('accountPage.sessions.device')}</th>
                {header('ip', t('accountPage.sessions.ip'))}
                {header('signedIn', t('accountPage.sessions.signedIn'))}
                {header('lastSeen', t('accountPage.sessions.lastSeen'))}
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((session) => (
                <tr key={session.id} className={session.current ? 'session-current' : undefined}>
                  <td title={session.user_agent}>{describeAgent(session.user_agent)}</td>
                  <td>{session.ip || '—'}</td>
                  <td>{formatRelative(session.created_at)}</td>
                  <td>{formatRelative(session.last_seen_at)}</td>
                  <td className="admin-actions">
                    {/* Ending the session in use is signing out, which the
                        account menu already does and says so. */}
                    {session.current ? (
                      <span className="role-badge">{t('accountPage.sessions.current')}</span>
                    ) : (
                      <button type="button" className="button" onClick={() => void revoke(session)}>
                        {t('accountPage.sessions.revoke')}
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {shown.length < sessions.length && (
        <button type="button" className="button" onClick={() => setAll(true)}>
          {t('accountPage.sessions.all', { count: sessions.length })}
        </button>
      )}
      {others.length > 0 && (
        <div className="danger-zone">
          <div>
            <h3 className="danger-zone-title">{t('accountPage.sessions.others')}</h3>
            <p className="admin-note">{t('accountPage.sessions.others.hint', { count: others.length })}</p>
          </div>
          <button type="button" className="button button-danger" onClick={() => void revokeOthers()}>
            {t('accountPage.sessions.others')}
          </button>
        </div>
      )}
    </div>
  )
}

/** "Chrome on Windows" from a user agent string: the two things somebody
 *  recognises their own sign-in by. The full string stays in the tooltip. */
export function describeAgent(agent: string): string {
  if (!agent) return '—'
  const browser = /Edg\//.test(agent)
    ? 'Edge'
    : /OPR\//.test(agent)
      ? 'Opera'
      : /Firefox\//.test(agent)
        ? 'Firefox'
        : /Chrome\//.test(agent)
          ? 'Chrome'
          : /Safari\//.test(agent)
            ? 'Safari'
            : ''
  const os = /Windows/.test(agent)
    ? 'Windows'
    : /Android/.test(agent)
      ? 'Android'
      : /iPhone|iPad/.test(agent)
        ? 'iOS'
        : /Mac OS X/.test(agent)
          ? 'macOS'
          : /Linux/.test(agent)
            ? 'Linux'
            : ''
  if (browser && os) return `${browser} · ${os}`
  // A script's agent is a product and a version ("Python-urllib/3.12"): the
  // product is what somebody recognises.
  return browser || os || agent.split(/[\s/]/)[0]!.slice(0, 40)
}
