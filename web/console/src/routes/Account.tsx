import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, changePassword, getSessions, revokeSession } from '../lib/api'
import type { SessionSummary } from '../lib/api'
import { formatRelative } from '../lib/format'
import { useAuth } from '../auth/AuthProvider'
import { AccountPreferences } from './AccountPreferences'
import { DesktopNotifications } from './DesktopNotifications'
import { useT } from '../i18n/I18nProvider'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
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
  const { principal } = useAuth()

  const isUser = principal?.auth_enabled === true && principal.user.kind === 'user'

  return (
    <section className="admin">
      <header className="admin-head">
        <h1>{t('accountPage.title')}</h1>
        <p className="admin-lede">{t('accountPage.lede')}</p>
      </header>
      {isUser ? (
        <>
          <AccountPreferences />
          <DesktopNotifications />
          <PasswordForm />
          <Sessions />
        </>
      ) : (
        <p className="admin-empty">{t('accountPage.notAUser')}</p>
      )}
    </section>
  )
}

function PasswordForm() {
  const t = useT()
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
      <form data-guard className="admin-form" onSubmit={onSubmit}>
        <input
          type="password"
          required
          autoComplete="current-password"
          placeholder={t('accountPage.password.current')}
          aria-label={t('accountPage.password.current')}
          value={current}
          onChange={(event) => setCurrent(event.target.value)}
        />
        <input
          type="password"
          required
          autoComplete="new-password"
          placeholder={t('accountPage.password.new')}
          aria-label={t('accountPage.password.new')}
          value={next}
          onChange={(event) => setNext(event.target.value)}
        />
        <input
          type="password"
          required
          autoComplete="new-password"
          placeholder={t('accountPage.password.repeat')}
          aria-label={t('accountPage.password.repeat')}
          value={repeat}
          onChange={(event) => setRepeat(event.target.value)}
        />
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? t('accountPage.password.saving') : t('accountPage.password.save')}
        </button>
      </form>
      <p className="admin-note">{t('accountPage.password.note')}</p>
    </div>
  )
}

const SESSIONS_CHANGED = 'helios:sessions-changed'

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
                <th scope="col">{t('accountPage.sessions.ip')}</th>
                <th scope="col">{t('accountPage.sessions.signedIn')}</th>
                <th scope="col">{t('accountPage.sessions.lastSeen')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {sessions.map((session) => (
                <tr key={session.id}>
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
  return browser || os || agent.slice(0, 40)
}
