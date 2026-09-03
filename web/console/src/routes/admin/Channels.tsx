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
import './admin.css'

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
  label: string
  placeholder?: string
  secret?: boolean
}

/** The config each kind needs, in the order somebody fills it in. The keys are
 *  the ones `internal/notify` reads; a name containing token/secret/password/key
 *  is redacted by the server, which is why Slack's is `webhook_secret_url`. */
const FIELDS: Record<NotificationChannel['kind'], Field[]> = {
  telegram: [
    { key: 'bot_token', label: 'Bot token', placeholder: '123456:ABC…', secret: true },
    { key: 'chat_id', label: 'Chat ID', placeholder: '-1001234567890' },
  ],
  webhook: [
    { key: 'url', label: 'URL', placeholder: 'https://example.com/hooks/helios' },
    { key: 'secret', label: 'Shared secret', secret: true },
  ],
  slack: [
    { key: 'webhook_secret_url', label: 'Incoming webhook URL', placeholder: 'https://hooks.slack.com/…', secret: true },
  ],
  email: [
    { key: 'host', label: 'SMTP host', placeholder: 'smtp.example.com' },
    { key: 'port', label: 'Port', placeholder: '587' },
    { key: 'from', label: 'From', placeholder: 'helios@example.com' },
    { key: 'to', label: 'To', placeholder: 'oncall@example.com' },
    { key: 'username', label: 'Username' },
    { key: 'password', label: 'Password', secret: true },
  ],
}

const KINDS = Object.keys(FIELDS) as NotificationChannel['kind'][]

export function Channels() {
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [deliveries, setDeliveries] = useState<DeliveryReceipt[]>([])
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<number | null>(null)

  const [name, setName] = useState('')
  const [kind, setKind] = useState<NotificationChannel['kind']>('telegram')
  const [config, setConfig] = useState<Record<string, string>>({})

  const load = useCallback(async () => {
    try {
      const [channelResponse, deliveryResponse] = await Promise.all([getChannels(), getDeliveries()])
      setChannels(channelResponse.channels ?? [])
      setDeliveries(deliveryResponse.deliveries ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The channels could not be read.')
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
      const payload = { name, kind, config, enabled: true }
      if (editing === null) await createChannel(payload)
      else await updateChannel(editing, payload)
      reset()
      setError(null)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The channel could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  function edit(channel: NotificationChannel) {
    setEditing(channel.id)
    setName(channel.name)
    setKind(channel.kind)
    // The markers come back as they arrived; a field left untouched keeps the
    // secret the server already holds.
    setConfig(Object.fromEntries(Object.entries(channel.config).map(([key, value]) => [key, String(value ?? '')])))
  }

  async function remove(channel: NotificationChannel) {
    try {
      await deleteChannel(channel.id)
      if (editing === channel.id) reset()
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The channel could not be deleted.')
    }
  }

  async function sendTest(channel: NotificationChannel) {
    setNotice(null)
    try {
      await testChannel(channel.id)
      setNotice(`A test message was sent to ${channel.name}.`)
      setError(null)
      await load()
    } catch (failure) {
      // The failure is the point of the button: it says what is wrong now,
      // rather than during the incident.
      setError(failure instanceof ApiError ? failure.message : 'The test message could not be sent.')
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        Telegram uses long polling, so it needs no inbound port and no public
        DNS name — a bot token and a chat ID are enough. Secrets are never read
        back; a field showing {SECRET_MARK} keeps what is stored.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      {notice && (
        <p className="admin-notice" role="status">
          {notice}
        </p>
      )}

      <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
        <input
          required
          placeholder="name"
          aria-label="Channel name"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
        <select
          aria-label="Channel kind"
          value={kind}
          onChange={(event) => {
            setKind(event.target.value as NotificationChannel['kind'])
            setConfig({})
          }}
        >
          {KINDS.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </select>

        {FIELDS[kind].map((field) => (
          <input
            key={field.key}
            type={field.secret && config[field.key] !== SECRET_MARK ? 'password' : 'text'}
            aria-label={field.label}
            placeholder={field.placeholder ?? field.label}
            value={config[field.key] ?? ''}
            onChange={(event) => setConfig({ ...config, [field.key]: event.target.value })}
          />
        ))}

        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Saving…' : editing === null ? 'Add channel' : 'Save channel'}
        </button>
        {editing !== null && (
          <button type="button" className="button" onClick={reset}>
            Cancel
          </button>
        )}
      </form>

      {channels.length === 0 ? (
        <p className="admin-empty">No channels yet, so a firing rule has nowhere to go.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Kind</th>
              <th scope="col">Destination</th>
              <th scope="col">Last delivery</th>
              <th scope="col">
                <span className="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {channels.map((channel) => (
              <tr key={channel.id} className={channel.enabled ? undefined : 'admin-row-off'}>
                <td>{channel.name}</td>
                <td>{channel.kind}</td>
                <td className="admin-faint">{describeDestination(channel)}</td>
                <td>{describeLastDelivery(channel.id, deliveries)}</td>
                <td className="admin-actions">
                  <button type="button" className="button" onClick={() => void sendTest(channel)}>
                    Send test
                  </button>
                  <button type="button" className="button" onClick={() => edit(channel)}>
                    Edit
                  </button>
                  <button type="button" className="button" onClick={() => void remove(channel)}>
                    Delete
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h2 className="admin-subhead">Recent deliveries</h2>
      <p className="admin-note">
        One row per attempt, with the error if there was one. A notification that
        failed silently is indistinguishable from one nobody read.
      </p>
      {deliveries.length === 0 ? (
        <p className="admin-empty">Nothing has been delivered yet.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">When</th>
              <th scope="col">Channel</th>
              <th scope="col">Notification</th>
              <th scope="col">Status</th>
              <th scope="col">Attempts</th>
              <th scope="col">Error</th>
            </tr>
          </thead>
          <tbody>
            {deliveries.slice(0, 50).map((delivery) => (
              <tr key={delivery.id}>
                <td title={delivery.created_at}>{formatRelative(delivery.created_at)}</td>
                <td>{channels.find((channel) => channel.id === delivery.channel_id)?.name ?? `#${delivery.channel_id}`}</td>
                <td>{delivery.notification}</td>
                <td className={`admin-status-${delivery.status}`}>{delivery.status}</td>
                <td className="num">{delivery.attempts}</td>
                <td className="admin-faint">{delivery.last_error ?? ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}

/** What a channel points at, without ever showing a secret: a chat ID or a host
 *  is enough to tell two channels apart. */
export function describeDestination(channel: NotificationChannel): string {
  const value = (key: string) => {
    const raw = channel.config[key]
    return raw === undefined || raw === null ? '' : String(raw)
  }
  switch (channel.kind) {
    case 'telegram':
      return value('chat_id') || 'no chat ID'
    case 'webhook':
      return value('url') || 'no URL'
    case 'slack':
      return value('webhook_secret_url') ? 'webhook set' : 'no webhook'
    case 'email':
      return [value('to'), value('host')].filter(Boolean).join(' via ') || 'no recipient'
    default:
      return ''
  }
}

function describeLastDelivery(channelId: number, deliveries: DeliveryReceipt[]): string {
  const last = deliveries.find((delivery) => delivery.channel_id === channelId)
  if (!last) return 'never tested'
  return `${last.status} · ${formatRelative(last.created_at)}`
}
