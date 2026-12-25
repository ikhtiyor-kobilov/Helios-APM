import { RequirePermission } from '../../auth/guards'
import { useResource } from '../../hooks/useResource'
import { LOCALES, LOCALE_NAMES } from '../../i18n/i18n'
import { getChannelPreview } from '../../lib/api'
import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  createChannel,
  deleteChannel,
  getChannels,
  getDeliveries,
  testChannel,
  updateChannel,
} from '../../lib/api'
import type { DeliveryReceipt, NotificationChannel } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { useConfirm } from '../../ui/Confirm'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useTerm } from '../../i18n/phrase'
import { useToast } from '../../ui/Toast'
import { Select } from '../../ui/Select'
import { useSort } from '../../ui/useSort'

/*
 * Notification channels, and the receipts that prove they work.
 *
 * Two decisions show through this screen. Secrets arrive as a fixed marker and
 * never as their value, so an unchanged field is sent back as the marker and
 * the server keeps what it has — the alternative is a form that silently wipes
 * a bot token every time somebody renames a channel.
 *
 * And every channel has a Send test button. A channel that has never been
 * tested is a channel that fails during the first outage, at 03:00, when
 * nobody has the patience to debug an SMTP host.
 */

/** The marker the API sends in place of a secret. Sending it back means keep. */
const SECRET_MARK = '•••••'

interface Field {
  key: string
  labelKey: string
  placeholder?: string
  secret?: boolean
}

/** The config each kind needs, in the order somebody fills it in. The keys are
 *  the ones `internal/notify` reads; a name containing token/secret/password/key
 *  is redacted by the server, which is why Slack's is `webhook_secret_url`. */
/* The labels are catalogue keys; the placeholders are examples of the value
   itself — a hostname, a chat id — and stay as they are in every language. */
const FIELDS: Record<NotificationChannel['kind'], Field[]> = {
  telegram: [
    { key: 'bot_token', labelKey: 'channels.field.botToken', placeholder: '123456:ABC…', secret: true },
    { key: 'chat_id', labelKey: 'channels.field.chatId', placeholder: '-1001234567890' },
  ],
  webhook: [
    { key: 'url', labelKey: 'channels.field.url', placeholder: 'https://example.com/hooks/sirius' },
    { key: 'secret', labelKey: 'channels.field.secret', secret: true },
  ],
  slack: [
    {
      key: 'webhook_secret_url',
      labelKey: 'channels.field.webhook',
      placeholder: 'https://hooks.slack.com/…',
      secret: true,
    },
  ],
  email: [
    { key: 'host', labelKey: 'channels.field.host', placeholder: 'smtp.example.com' },
    { key: 'port', labelKey: 'channels.field.port', placeholder: '587' },
    { key: 'from', labelKey: 'channels.field.from', placeholder: 'sirius@example.com' },
    { key: 'to', labelKey: 'channels.field.to', placeholder: 'oncall@example.com' },
    { key: 'username', labelKey: 'channels.field.username' },
    { key: 'password', labelKey: 'channels.field.password', secret: true },
  ],
  // An Events API v2 integration key on the PagerDuty service.
  pagerduty: [{ key: 'routing_key', labelKey: 'channels.field.routingKey', placeholder: 'R0123…', secret: true }],
  opsgenie: [
    { key: 'api_key', labelKey: 'channels.field.apiKey', secret: true },
    { key: 'region', labelKey: 'channels.field.region', placeholder: 'us · eu' },
  ],
}

const KINDS = Object.keys(FIELDS) as NotificationChannel['kind'][]

export function Channels() {
  const t = useT()
  const term = useTerm()
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [deliveries, setDeliveries] = useState<DeliveryReceipt[]>([])
  const channelName = (id: number) => channels.find((channel) => channel.id === id)?.name ?? `#${id}`
  // Sorted before the fifty are cut, so "failed" brings every failure the
  // list holds to the top, not only the newest page's.
  const { sorted: sortedDeliveries, header: deliveryHeader } = useSort(deliveries, {
    when: { compare: (a, b) => Date.parse(a.created_at) - Date.parse(b.created_at), numeric: true },
    channel: { compare: (a, b) => channelName(a.channel_id).localeCompare(channelName(b.channel_id)) },
    status: { compare: (a, b) => a.status.localeCompare(b.status) },
    attempts: { compare: (a, b) => a.attempts - b.attempts, numeric: true },
  })
  const toast = useToast()
  /* Inline for a list that could not be read, in the corner for anything an
     action did: see ui/Toast.tsx. */
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<NotificationChannel | null>(null)
  // A refused test is retried for some seconds before it is reported.
  const [testing, setTesting] = useState<number | null>(null)

  const [name, setName] = useState('')
  const [kind, setKind] = useState<NotificationChannel['kind']>('telegram')
  const [config, setConfig] = useState<Record<string, string>>({})

  const [loaded, setLoaded] = useState(false)
  const confirm = useConfirm()
  const load = useCallback(async () => {
    try {
      const [channelResponse, deliveryResponse] = await Promise.all([getChannels(), getDeliveries()])
      setChannels(channelResponse.channels ?? [])
      setDeliveries(deliveryResponse.deliveries ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('channels.error.read'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  function reset() {
    setEditing(null)
    setName('')
    setKind('telegram')
    setConfig({})
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      // An edit is not a way to switch a channel back on.
      const payload = { name, kind, config, enabled: editing?.enabled ?? true }
      if (editing === null) await createChannel(payload)
      else await updateChannel(editing.id, payload)
      reset()
      await load()
      toast.ok(t('channels.saved', { channel: name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('channels.error.save'))
    } finally {
      setBusy(false)
    }
  }

  function edit(channel: NotificationChannel) {
    setEditing(channel)
    setName(channel.name)
    setKind(channel.kind)
    // The markers come back as they arrived; a field left untouched keeps the
    // secret the server already holds.
    setConfig(Object.fromEntries(Object.entries(channel.config).map(([key, value]) => [key, String(value ?? '')])))
  }

  async function remove(channel: NotificationChannel) {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: channel.name }),
      body: t('channels.delete.body'),
      confirmLabel: t('admin.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteChannel(channel.id)
      if (editing?.id === channel.id) reset()
      await load()
      toast.ok(t('channels.deleted', { channel: channel.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('channels.error.delete'))
    }
  }

  async function toggle(channel: NotificationChannel) {
    try {
      const { name, kind, config } = channel
      await updateChannel(channel.id, { name, kind, config, enabled: !channel.enabled })
      if (editing?.id === channel.id) reset()
      await load()
      toast.ok(t(channel.enabled ? 'channels.disabled' : 'channels.enabled', { channel: name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('channels.error.save'))
    }
  }

  async function sendTest(channel: NotificationChannel) {
    setTesting(channel.id)
    try {
      await testChannel(channel.id)
      toast.ok(t('channels.tested', { channel: channel.name }))
      await load()
    } catch (failure) {
      // The failure is the point of the button: it says what is wrong now,
      // rather than during the incident. It is a toast like the rest, and a
      // toast carrying a failure stays until it is dismissed.
      toast.error(failure instanceof ApiError ? failure.message : t('channels.error.test'))
      await load()
    } finally {
      setTesting(null)
    }
  }

  return (
    <div className="admin-panel">
      {/* This was three sentences of English in the middle of a console
          whose every other string is a catalogue key. */}
      <p className="admin-note">{t('channels.note', { marker: SECRET_MARK })}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <MessagePreview />

      <RequirePermission permission="channels:write" fallback={<p className="admin-note">{t('admin.readOnly')}</p>}>
        <form data-guard className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
          <input
            required
            placeholder={t('channels.name.placeholder')}
            aria-label={t('channels.name')}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          <Select
            label={t('channels.kind')}
            value={kind}
            onChange={(value) => {
              setKind(value as NotificationChannel['kind'])
              setConfig({})
            }}
            options={KINDS.map((value) => ({ value, label: value }))}
          />

          {FIELDS[kind].map((field) => (
            <input
              key={field.key}
              type={field.secret && config[field.key] !== SECRET_MARK ? 'password' : 'text'}
              aria-label={t(field.labelKey)}
              placeholder={field.placeholder ?? t(field.labelKey)}
              value={config[field.key] ?? ''}
              onChange={(event) => setConfig({ ...config, [field.key]: event.target.value })}
            />
          ))}

          <button className="button button-primary" type="submit" disabled={busy}>
            {busy ? t('settings.saving') : editing === null ? t('channels.add') : t('channels.save')}
          </button>
          {editing !== null && (
            <button type="button" className="button" onClick={reset}>
              {t('incidents.cancel')}
            </button>
          )}
        </form>
      </RequirePermission>

      {channels.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('channels.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('rules.column.kind')}</th>
                <th scope="col">{t('channels.column.destination')}</th>
                <th scope="col">{t('channels.column.lastDelivery')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {channels.map((channel) => (
                <tr key={channel.id} className={channel.enabled ? undefined : 'admin-row-off'}>
                  <td>{channel.name}</td>
                  <td>{channel.kind}</td>
                  <td className="admin-faint">{describeDestination(t, channel)}</td>
                  <td>{describeLastDelivery(t, term, channel.id, deliveries)}</td>
                  <td className="admin-actions">
                    <RequirePermission permission="channels:write">
                      <button type="button" className="button" disabled={testing !== null} onClick={() => void sendTest(channel)}>
                        {testing === channel.id ? t('channels.sendingTest') : t('channels.sendTest')}
                      </button>
                      <button type="button" className="button" onClick={() => void toggle(channel)}>
                        {channel.enabled ? t('users.disable') : t('users.enable')}
                      </button>
                      <button type="button" className="button" onClick={() => edit(channel)}>
                        {t('rules.edit')}
                      </button>
                      <button type="button" className="button" onClick={() => void remove(channel)}>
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

      <h2 className="admin-subhead">{t('channels.deliveries')}</h2>
      <p className="admin-note">{t('channels.deliveries.note')}</p>
      {deliveries.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('channels.deliveries.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                {deliveryHeader('when', t('admin.column.when'))}
                {deliveryHeader('channel', t('channels.name'))}
                <th scope="col">{t('channels.column.notification')}</th>
                {deliveryHeader('status', t('admin.column.status'))}
                {deliveryHeader('attempts', t('channels.column.attempts'))}
                <th scope="col">{t('channels.column.error')}</th>
              </tr>
            </thead>
            <tbody>
              {sortedDeliveries.slice(0, 50).map((delivery) => (
                <tr key={delivery.id}>
                  <td title={delivery.created_at}>{formatRelative(delivery.created_at)}</td>
                  <td>{channelName(delivery.channel_id)}</td>
                  <td>{term('channels.notification', delivery.notification)}</td>
                  <td className={`admin-status-${delivery.status}`}>{term('channels.status', delivery.status)}</td>
                  <td className="num">{delivery.attempts}</td>
                  <td className="admin-faint">{delivery.last_error ?? ''}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

/** What a channel points at, without ever showing a secret: a chat ID or a host
 *  is enough to tell two channels apart. */
function describeDestination(t: ReturnType<typeof useT>, channel: NotificationChannel): string {
  const value = (key: string) => {
    const raw = channel.config[key]
    return raw === undefined || raw === null ? '' : String(raw)
  }
  switch (channel.kind) {
    case 'telegram':
      return value('chat_id') || t('channels.destination.none')
    case 'webhook':
      return value('url') || t('channels.destination.none')
    case 'slack':
      return t(value('webhook_secret_url') ? 'channels.destination.hidden' : 'channels.destination.none')
    case 'email':
      return [value('to'), value('host')].filter(Boolean).join(' · ') || t('channels.destination.none')
    case 'pagerduty':
      return t(value('routing_key') ? 'channels.destination.hidden' : 'channels.destination.none')
    case 'opsgenie':
      return value('api_key') ? `${t('channels.destination.hidden')} · ${value('region') || 'us'}` : t('channels.destination.none')
    default:
      return ''
  }
}

function describeLastDelivery(
  t: (key: string) => string,
  term: (prefix: string, value: string) => string,
  channelId: number,
  deliveries: DeliveryReceipt[],
): string {
  const last = deliveries.find((delivery) => delivery.channel_id === channelId)
  if (!last) return t('channels.neverTested')
  return `${term('channels.status', last.status)} · ${formatRelative(last.created_at)}`
}

/*
 * What a message will read like, in each language, before one is sent.
 *
 * The language every channel writes in is an instance setting; picking it
 * blind meant sending a test to find out. This asks the server for the test
 * message in a language (GET /channel-preview) — the same words the real test
 * sends — and draws it as a chat bubble. Unpicked, it is the instance's own.
 */
function MessagePreview() {
  const t = useT()
  const [lang, setLang] = useState<string>('')
  const preview = useResource((signal) => getChannelPreview(lang, signal).catch(() => null), [lang], 0)
  const shown = preview.data
  return (
    <section className="message-preview" aria-labelledby="message-preview-title">
      <div className="message-preview-head">
        <h2 id="message-preview-title" className="admin-subhead">
          {t('channels.preview')}
        </h2>
        <div className="filter-chips" role="group" aria-label={t('channels.preview.language')}>
          {LOCALES.map((code) => (
            <button key={code} type="button" className="button chip" aria-pressed={(shown?.lang ?? lang) === code} onClick={() => setLang(code)}>
              {LOCALE_NAMES[code]}
            </button>
          ))}
        </div>
      </div>
      {shown && (
        <div className="message-bubble" lang={shown.lang}>
          <strong>{shown.title}</strong>
          <p>{shown.body}</p>
        </div>
      )}
      <p className="admin-note">{t('channels.preview.note')}</p>
    </section>
  )
}
