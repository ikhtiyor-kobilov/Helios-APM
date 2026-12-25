import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { RequirePermission } from '../../auth/guards'
import { ApiError, deletePolicy, getChannels, getPolicies, savePolicy } from '../../lib/api'
import type { AlertPolicy, AlertPolicyInput, NotificationChannel, RuleKind, Severity } from '../../lib/api'
import { useConfirm } from '../../ui/Confirm'
import { ListEmpty } from './ListEmpty'
import { severityLabel } from '../../lib/severity'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useToast } from '../../ui/Toast'

/*
 * Alert policies: "every critical alert in production pages the on-call",
 * written once instead of on every rule. A policy adds channels to whatever
 * its rules already name; it never takes one away, so adding a policy cannot
 * silence anything.
 */

const SEVERITIES: Severity[] = ['critical', 'warning', 'info']
const KINDS: RuleKind[] = ['health', 'threshold', 'baseline_deviation', 'heartbeat', 'log_match', 'synthetic']

function blank(): AlertPolicyInput {
  return { name: '', enabled: true, severities: [], services: [], environments: [], kinds: [], channel_ids: [] }
}

/** Comma-separated text to a list, and back: services and environments are
 *  free-form names, which a set of checkboxes could not offer. */
const toList = (text: string) =>
  text
    .split(',')
    .map((part) => part.trim())
    .filter(Boolean)

function toggle<T>(list: T[] | null, value: T, on: boolean): T[] {
  const current = list ?? []
  return on ? [...current, value] : current.filter((item) => item !== value)
}

export function Policies() {
  const t = useT()
  const toast = useToast()
  const [policies, setPolicies] = useState<AlertPolicy[]>([])
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<number | null>(null)
  const [draft, setDraft] = useState<AlertPolicyInput>(blank)
  // Kept as typed, so a trailing comma is not eaten mid-word.
  const [services, setServices] = useState('')
  const [environments, setEnvironments] = useState('')

  const [loaded, setLoaded] = useState(false)
  const confirm = useConfirm()
  const load = useCallback(async () => {
    try {
      const [policyResponse, channelResponse] = await Promise.all([getPolicies(), getChannels()])
      setPolicies(policyResponse.policies ?? [])
      setChannels(channelResponse.channels ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('policies.error.read'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  function reset() {
    setEditing(null)
    setDraft(blank())
    setServices('')
    setEnvironments('')
  }

  function edit(policy: AlertPolicy) {
    const { id, ...rest } = policy
    setEditing(id)
    setDraft(rest)
    setServices((policy.services ?? []).join(', '))
    setEnvironments((policy.environments ?? []).join(', '))
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await savePolicy(editing, { ...draft, services: toList(services), environments: toList(environments) })
      toast.ok(t('policies.saved', { policy: draft.name }))
      reset()
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('policies.error.save'))
    } finally {
      setBusy(false)
    }
  }

  async function switchPolicy(policy: AlertPolicy) {
    try {
      const { id, ...rest } = policy
      await savePolicy(id, { ...rest, enabled: !policy.enabled })
      if (editing === id) reset()
      await load()
      toast.ok(t(policy.enabled ? 'policies.disabled' : 'policies.enabled', { policy: policy.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('policies.error.save'))
    }
  }

  async function remove(policy: AlertPolicy) {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: policy.name }),
      body: t('policies.delete.body'),
      confirmLabel: t('admin.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deletePolicy(policy.id)
      if (editing === policy.id) reset()
      await load()
      toast.ok(t('policies.deleted', { policy: policy.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('policies.error.save'))
    }
  }

  const any = t('policies.any')
  const names = (ids: number[] | null) =>
    (ids ?? []).map((id) => channels.find((channel) => channel.id === id)?.name ?? `#${id}`).join(', ')

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('policies.note')}</p>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <RequirePermission permission="alerts:write" fallback={<p className="admin-note">{t('admin.readOnly')}</p>}>
        <form data-guard className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
          <input
            required
            aria-label={t('policies.name')}
            placeholder={t('policies.name')}
            value={draft.name}
            onChange={(event) => setDraft({ ...draft, name: event.target.value })}
          />
          <input
            aria-label={t('policies.services')}
            placeholder={t('policies.services.placeholder')}
            value={services}
            onChange={(event) => setServices(event.target.value)}
          />
          <input
            aria-label={t('policies.environments')}
            placeholder={t('policies.environments.placeholder')}
            value={environments}
            onChange={(event) => setEnvironments(event.target.value)}
          />

          <fieldset className="admin-fieldset">
            <legend>{t('policies.severities')}</legend>
            {SEVERITIES.map((severity) => (
              <label key={severity} className="admin-check">
                <input
                  type="checkbox"
                  checked={(draft.severities ?? []).includes(severity)}
                  onChange={(event) =>
                    setDraft({ ...draft, severities: toggle(draft.severities, severity, event.target.checked) })
                  }
                />
                {severityLabel(t, severity)}
              </label>
            ))}
          </fieldset>

          <fieldset className="admin-fieldset">
            <legend>{t('policies.kinds')}</legend>
            {KINDS.map((kind) => (
              <label key={kind} className="admin-check">
                <input
                  type="checkbox"
                  checked={(draft.kinds ?? []).includes(kind)}
                  onChange={(event) => setDraft({ ...draft, kinds: toggle(draft.kinds, kind, event.target.checked) })}
                />
                {t(`rules.kind.${kind}`)}
              </label>
            ))}
          </fieldset>

          <fieldset className="admin-fieldset">
            <legend>{t('rules.notify')}</legend>
            {channels.length === 0 ? (
              <p className="admin-empty">{t('rules.noChannels')}</p>
            ) : (
              channels.map((channel) => (
                <label key={channel.id} className="admin-check">
                  <input
                    type="checkbox"
                    checked={(draft.channel_ids ?? []).includes(channel.id)}
                    onChange={(event) =>
                      setDraft({ ...draft, channel_ids: toggle(draft.channel_ids, channel.id, event.target.checked) })
                    }
                  />
                  {channel.name} <span className="admin-faint">({channel.kind})</span>
                </label>
              ))
            )}
          </fieldset>

          <button className="button button-primary" type="submit" disabled={busy}>
            {editing === null ? t('policies.add') : t('policies.save')}
          </button>
          {editing !== null && (
            <button type="button" className="button" onClick={reset}>
              {t('incidents.cancel')}
            </button>
          )}
        </form>
      </RequirePermission>

      {policies.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('policies.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('policies.severities')}</th>
                <th scope="col">{t('policies.services')}</th>
                <th scope="col">{t('policies.environments')}</th>
                <th scope="col">{t('policies.kinds')}</th>
                <th scope="col">{t('rules.notify')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {policies.map((policy) => (
                <tr key={policy.id} className={policy.enabled ? undefined : 'admin-row-off'}>
                  <td>{policy.name}</td>
                  <td>{policy.severities?.map((severity) => severityLabel(t, severity)).join(', ') || any}</td>
                  <td>{policy.services?.join(', ') || any}</td>
                  <td>{policy.environments?.join(', ') || any}</td>
                  <td>{policy.kinds?.map((kind) => t(`rules.kind.${kind}`)).join(', ') || any}</td>
                  <td>{names(policy.channel_ids)}</td>
                  <td className="admin-actions">
                    <RequirePermission permission="alerts:write">
                      <button type="button" className="button" onClick={() => void switchPolicy(policy)}>
                        {policy.enabled ? t('users.disable') : t('users.enable')}
                      </button>
                      <button type="button" className="button" onClick={() => edit(policy)}>
                        {t('rules.edit')}
                      </button>
                      <button type="button" className="button" onClick={() => void remove(policy)}>
                        {t('admin.delete')}
                      </button>
                    </RequirePermission>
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
