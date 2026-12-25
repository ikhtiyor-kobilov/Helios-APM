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
import { CopyButton } from '../../ui/CopyButton'

import { formatRelative } from '../../lib/format'
import { Sheet } from '../../ui/Sheet'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'
import { RoleCards } from './RoleCards'
import './users.css'
/*
 * Invitations.
 *
 * The link is shown once and never again, so it gets a box that stays on screen
 * until it is dismissed rather than a toast that disappears while somebody is
 * still finding the chat window to paste it into.
 */


export function Invitations() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const [invitations, setInvitations] = useState<Invitation[]>([])
  const [error, setError] = useState<string | null>(null)
  const [link, setLink] = useState<{ email: string; url: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const [email, setEmail] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [inviting, setInviting] = useState(false)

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
      setRole('viewer')
      setError(null)
      setInviting(false)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.createInvitation'))
    } finally {
      setBusy(false)
    }
  }

  async function withdraw(invitation: Invitation) {
    // Asked first: the link already sent stops working, and only a new
    // invitation with a new link replaces it.
    const yes = await confirm({
      title: t('invitations.withdraw.title', { email: invitation.email }),
      body: t('invitations.withdraw.body'),
      confirmLabel: t('invitations.withdraw'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteInvitation(invitation.id)
      await load()
      toast.ok(t('invitations.withdrawn', { email: invitation.email }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.withdrawInvitation'))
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

      <div className="admin-toolbar">
        <button type="button" className="button button-primary" onClick={() => setInviting(true)}>
          <span aria-hidden="true">+ </span>
          {t('invitations.new')}
        </button>
      </div>

      {inviting && (
        <Sheet title={t('invitations.new')} description={t('invitations.note')} onClose={() => setInviting(false)}>
          <form data-guard className="sheet-form" onSubmit={onInvite}>
            {error && (
              <p className="admin-error" role="alert">
                {error}
              </p>
            )}
            <label className="users-field">
              <span>{t('invitations.emailToInvite')}</span>
              <input
                type="email"
                required
                placeholder={t('invitations.email.placeholder')}
                value={email}
                onChange={(event) => setEmail(event.target.value)}
              />
            </label>
            <RoleCards value={role} onChange={setRole} />
            <div className="sheet-actions">
              <button type="button" className="button" onClick={() => setInviting(false)}>
                {t('common.cancel')}
              </button>
              <button className="button button-primary" type="submit" disabled={busy}>
                {busy ? t('invitations.inviting') : t('invitations.invite')}
              </button>
            </div>
          </form>
        </Sheet>
      )}

      {invitations.length === 0 ? (
        <ListEmpty
          loaded={loaded}
          failed={error !== null}
          action={
            <button type="button" className="button button-primary" onClick={() => setInviting(true)}>
              {t('invitations.new')}
            </button>
          }
        >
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
                  <td>
                    <span className={`user-state invitation-${invitation.status}`}>{t(`invitations.status.${invitation.status}`)}</span>
                  </td>
                  <td title={invitation.expires_at}>{formatRelative(invitation.expires_at)}</td>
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
