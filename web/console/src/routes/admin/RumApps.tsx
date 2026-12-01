import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { useAuth } from '../../auth/AuthProvider'
import { useT } from '../../i18n/I18nProvider'
import { ApiError } from '../../lib/api'
import {
  createRumApp,
  deleteRumApp,
  getRumApps,
  rotateRumKey,
  updateRumApp,
  type RumApp,
  type RumPlatform,
} from '../../lib/api/rum'
import { formatPercent, formatRelative } from '../../lib/format'
import { useConfirm } from '../../ui/Confirm'
import { CopyButton } from '../../ui/CopyButton'
import { Select } from '../../ui/Select'
import { useToast } from '../../ui/Toast'
import { ListEmpty } from './ListEmpty'
import './admin.css'

/*
 * RUM apps: the applications whose users HELIOS measures in their browser or
 * on their phone. Each gets a public key — public because it is printed in
 * every page the app serves — that can only write this app's RUM data, from
 * the origins listed here, at a bounded rate. A web app is set up with one
 * script tag; a phone app points the OpenTelemetry SDK's OTLP exporter at
 * the two paths shown.
 */

interface Draft {
  name: string
  platform: RumPlatform
  origins: string
  rate: string
  console: boolean
}

const blank = (): Draft => ({ name: '', platform: 'web', origins: '', rate: '100', console: false })

function originsOf(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export function webSnippet(origin: string, key: string, sampleRate: number): string {
  const rate = sampleRate < 1 ? ` data-sample-rate="${sampleRate}"` : ''
  return `<script defer src="${origin}/rum/helios-rum.js" data-key="${key}"${rate}\n        data-environment="production" data-version="1.0.0"></script>`
}

function mobileConfig(origin: string, key: string): string {
  return [
    `traces endpoint  ${origin}/v1/rum/traces`,
    `logs endpoint    ${origin}/v1/rum/logs`,
    `protocol         http/protobuf`,
    `header           X-Helios-Rum-Key: ${key}`,
    `resource         service.version=<app version>, deployment.environment.name=production`,
  ].join('\n')
}

export function RumApps() {
  const t = useT()
  const toast = useToast()
  const confirm = useConfirm()
  const { can } = useAuth()
  const writable = can('settings:write')
  const [apps, setApps] = useState<RumApp[]>([])
  const [error, setError] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState<Draft>(blank)
  const [open, setOpen] = useState<number | null>(null)
  const origin = window.location.origin

  const load = useCallback(async () => {
    try {
      setApps((await getRumApps()).apps ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('rumApps.error.read'))
    } finally {
      setLoaded(true)
    }
    // t is stable for a locale; reading again on a language switch is not needed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function submit(event: FormEvent) {
    event.preventDefault()
    const rate = Number(draft.rate) / 100
    setBusy(true)
    try {
      const created = await createRumApp({
        name: draft.name.trim(),
        platform: draft.platform,
        allowed_origins: draft.platform === 'web' ? originsOf(draft.origins) : [],
        sample_rate: Number.isFinite(rate) && rate > 0 ? Math.min(rate, 1) : 1,
        console: draft.platform === 'web' && draft.console,
      })
      toast.ok(t('rumApps.created', { app: created.name }))
      setDraft(blank())
      setOpen(created.id)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rumApps.error.save'))
    } finally {
      setBusy(false)
    }
  }

  async function patch(app: RumApp, change: Parameters<typeof updateRumApp>[1]) {
    try {
      await updateRumApp(app.id, change)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rumApps.error.save'))
    }
  }

  async function rotate(app: RumApp) {
    const yes = await confirm({
      title: t('rumApps.rotate.title', { app: app.name }),
      body: t('rumApps.rotate.body'),
      confirmLabel: t('rumApps.rotate'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await rotateRumKey(app.id)
      toast.ok(t('rumApps.rotated', { app: app.name }))
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rumApps.error.save'))
    }
  }

  async function remove(app: RumApp) {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: app.name }),
      body: t('rumApps.delete.body'),
      confirmLabel: t('admin.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteRumApp(app.id)
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rumApps.error.save'))
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('rumApps.note')}</p>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {writable && (
        <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
          <input
            required
            aria-label={t('rumApps.name')}
            placeholder={t('rumApps.name.placeholder')}
            pattern="[A-Za-z0-9][A-Za-z0-9._-]{0,63}"
            value={draft.name}
            onChange={(event) => setDraft({ ...draft, name: event.target.value })}
          />
          <Select
            label={t('rumApps.platform')}
            value={draft.platform}
            onChange={(value) => setDraft({ ...draft, platform: value as RumPlatform })}
            options={[
              { value: 'web', label: t('rum.platform.web') },
              { value: 'android', label: t('rum.platform.android') },
              { value: 'ios', label: t('rum.platform.ios') },
            ]}
          />
          {draft.platform === 'web' && (
            <input
              aria-label={t('rumApps.origins')}
              placeholder={t('rumApps.origins.placeholder')}
              value={draft.origins}
              onChange={(event) => setDraft({ ...draft, origins: event.target.value })}
            />
          )}
          <label className="admin-labelled">
            <span>{t('rumApps.rate')}</span>
            <input type="number" min={1} max={100} value={draft.rate} onChange={(event) => setDraft({ ...draft, rate: event.target.value })} />
          </label>
          {draft.platform === 'web' && (
            <label className="admin-check">
              <input type="checkbox" checked={draft.console} onChange={(event) => setDraft({ ...draft, console: event.target.checked })} />
              {t('rumApps.console')}
            </label>
          )}
          <button className="button button-primary" type="submit" disabled={busy}>
            {t('rumApps.add')}
          </button>
        </form>
      )}

      {apps.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('rumApps.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('rumApps.platform')}</th>
                <th scope="col">{t('rumApps.origins')}</th>
                <th scope="col" className="num">{t('rumApps.rate')}</th>
                <th scope="col">{t('rumApps.key')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {apps.map((app) => (
                <RumAppRow
                  key={app.id}
                  app={app}
                  open={open === app.id}
                  writable={writable}
                  origin={origin}
                  onToggle={() => setOpen(open === app.id ? null : app.id)}
                  onEnable={(enabled) => void patch(app, { enabled })}
                  onConsole={(on) => void patch(app, { console: on })}
                  onRotate={() => void rotate(app)}
                  onRemove={() => void remove(app)}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

function RumAppRow({
  app,
  open,
  writable,
  origin,
  onToggle,
  onEnable,
  onConsole,
  onRotate,
  onRemove,
}: {
  app: RumApp
  open: boolean
  writable: boolean
  origin: string
  onToggle: () => void
  onEnable: (enabled: boolean) => void
  onConsole: (on: boolean) => void
  onRotate: () => void
  onRemove: () => void
}) {
  const t = useT()
  const setup = app.platform === 'web' ? webSnippet(origin, app.public_key, app.sample_rate) : mobileConfig(origin, app.public_key)
  return (
    <>
      <tr className={app.enabled ? undefined : 'admin-row-off'}>
        <td>
          {app.name}
          {app.console && <span className="admin-faint"> · {t('rumApps.isConsole')}</span>}
          <div className="admin-faint">{t('rumApps.createdBy', { who: app.created_by || '—', when: formatRelative(app.created_at) })}</div>
        </td>
        <td>{t(`rum.platform.${app.platform}`)}</td>
        <td className="admin-faint">
          {app.platform !== 'web' ? '—' : app.allowed_origins.length > 0 ? app.allowed_origins.join(', ') : t('rumApps.anyOrigin')}
        </td>
        <td className="num">{formatPercent(app.sample_rate)}</td>
        <td>
          <code>{app.public_key}</code> <CopyButton text={app.public_key} />
        </td>
        <td className="admin-actions">
          <button type="button" className="button" onClick={onToggle} aria-expanded={open}>
            {t('rumApps.setup')}
          </button>
          {writable && (
            <>
              <button type="button" className="button" onClick={() => onEnable(!app.enabled)}>
                {app.enabled ? t('rumApps.disable') : t('rumApps.enable')}
              </button>
              {app.platform === 'web' && (
                <button type="button" className="button" onClick={() => onConsole(!app.console)}>
                  {app.console ? t('rumApps.console.off') : t('rumApps.console.on')}
                </button>
              )}
              <button type="button" className="button" onClick={onRotate}>
                {t('rumApps.rotate')}
              </button>
              <button type="button" className="button" onClick={onRemove}>
                {t('admin.delete')}
              </button>
            </>
          )}
        </td>
      </tr>
      {open && (
        <tr>
          <td colSpan={6}>
            <p className="admin-note">{t(app.platform === 'web' ? 'rumApps.setup.web' : 'rumApps.setup.mobile')}</p>
            <pre className="rum-setup">{setup}</pre>
            <CopyButton text={setup} />
            {app.platform === 'web' && <p className="admin-faint">{t('rumApps.setup.public')}</p>}
          </td>
        </tr>
      )}
    </>
  )
}
