import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  createInvitation,
  deleteInvitation,
  getInvitations,
} from '../../lib/api'
import type { Invitation, Role } from '../../lib/api'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { Select } from '../../ui/Select'
import { CopyButton } from '../../ui/CopyButton'

/*
 * Invitations.
 *
 * The link is shown once and never again, so it gets a box that stays on screen
 * until it is dismissed rather than a toast that disappears while somebody is
 * still finding the chat window to paste it into.
 */

const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

export function Invitations() {
  const t = useT()
  const [invitations, setInvitations] = useState<Invitation[]>([])
  const [error, setError] = useState<string | null>(null)
  const [link, setLink] = useState<{ email: string; url: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const [email, setEmail] = useState('')
  const [role, setRole] = useState<Role>('viewer')

  const [loaded, setLoaded] = useState(false)
  const load = useCallback(async () => {
    try {
      const response = await getInvitations()
      setInvitations(response.invitations ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.invitations'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function onInvite(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const created = await createInvitation({ email, role })
      // Absolute, because the person receiving it is not on this page and a
      // path alone is not something they can click.
      setLink({ email: created.invitation.email, url: `${window.location.origin}${created.link_shown_once}` })
      setEmail('')
      setError(null)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.createInvitation'))
    } finally {
      setBusy(false)
    }
  }

  async function withdraw(invitation: Invitation) {
    try {
      await deleteInvitation(invitation.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.withdrawInvitation'))
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('invitations.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {link && (
        <div className="admin-secret">
          <strong>{t('invitations.sendTo', { email: link.email })}</strong>
          <code>{link.url}</code>
          <CopyButton text={link.url} />
          <button type="button" className="button" onClick={() => setLink(null)}>
            {t('invitations.dismiss')}
          </button>
        </div>
      )}

      <form data-guard className="admin-form" onSubmit={onInvite}>
        <input
          type="email"
          required
          placeholder={t('invitations.email.placeholder')}
          aria-label={t('invitations.emailToInvite')}
          value={email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <Select
          label={t('admin.column.role')}
          value={role}
          onChange={(value) => setRole(value as Role)}
          options={ROLES.map((name) => ({ value: name, label: t(`role.${name}`) }))}
        />
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? t('invitations.inviting') : t('invitations.invite')}
        </button>
      </form>

      {invitations.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('invitations.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.email')}</th>
                <th scope="col">{t('admin.column.role')}</th>
                <th scope="col">{t('admin.column.status')}</th>
                <th scope="col">{t('admin.column.expires')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {invitations.map((invitation) => (
                <tr key={invitation.id}>
                  <td>{invitation.email}</td>
                  <td>{t(`role.${invitation.role}`)}</td>
                  <td className={`admin-status-${invitation.status}`}>{invitation.status}</td>
                  <td>{invitation.expires_at.slice(0, 10)}</td>
                  <td className="admin-actions">
                    <button type="button" className="button" onClick={() => void withdraw(invitation)}>
                      {invitation.status === 'pending'
                        ? t('invitations.withdraw')
                        : t('invitations.remove')}
                    </button>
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
