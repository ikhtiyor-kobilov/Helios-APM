import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'

import { useAuth } from '../../auth/AuthProvider'
import { ApiError, RETENTION_PILLARS, getAudit, getSettings, saveSettings } from '../../lib/api'
import type { AuditEntry, InstanceSettings, PillarRetention, PillarRetentions } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import './admin.css'
import { useI18n, useT } from '../../i18n/I18nProvider'
import { LOCALES, LOCALE_NAMES } from '../../i18n/i18n'
import { useConfirm } from '../../ui/Confirm'
import { Select } from '../../ui/Select'
import { useFieldTarget } from '../../ui/useFieldTarget'
import { ConfigTransfer } from './ConfigTransfer'
import { resolveTier, retentionShrinks, settingChanges, shown } from './settingsDiff'

/*
 * Instance settings.
 *
 * The two endpoints are the ones quick setup hands to strangers, so they are
 * settings rather than something derived from the listen address: the address
 * SIRIUS binds is almost never the address a service on another host reaches it
 * by. Retention is here because it is expensive to get wrong in a restart loop,
 * and because a number that never reaches the storage engine is a number an
 * operator believes while the disk fills anyway.
 *
 * Laid out as settings rows — what it does on the left, the control on the
 * right — grouped by what they are for. A row that differs from what is saved
 * says "changed"; one that differs from the instance's default offers it back.
 * A save shows its before → after first, and a retention that would delete
 * data says which data, because a TTL lowered by mistake cannot be undone.
 */

/** The shape the API expects when a pillar override is written for the first
 *  time. An older settings row carries no `pillars` at all, and sending a
 *  partial object would leave the other three pillars undefined rather than at
 *  their defaults. */
const emptyPillars: PillarRetentions = {
  traces: { hot_days: 0, aggregated_days: 0 },
  logs: { hot_days: 0, aggregated_days: 0 },
  metrics: { hot_days: 0, aggregated_days: 0 },
  profiles: { hot_days: 0, aggregated_days: 0 },
}

function SettingRow({
  label,
  htmlFor,
  labelId,
  hint,
  changed,
  onReset,
  children,
}: {
  label: string
  htmlFor?: string
  labelId?: string
  hint?: string
  changed: boolean
  /** Given when the value is not the default: puts the default back. */
  onReset?: () => void
  children: ReactNode
}) {
  const t = useT()
  return (
    <div className={`setting-row${changed ? ' setting-row-changed' : ''}`}>
      <div className="setting-row-text">
        <label htmlFor={htmlFor} id={labelId} className="setting-row-label">
          {label}
          {changed && <span className="setting-badge">{t('settings.badge.changed')}</span>}
        </label>
        {hint && <p className="admin-fields-hint">{hint}</p>}
      </div>
      <div className="setting-row-control">
        {children}
        {onReset && (
          <button type="button" className="button setting-reset" onClick={onReset} title={t('settings.reset.hint')} aria-label={t('settings.reset.aria', { field: label })}>
            ↺ {t('settings.reset')}
          </button>
        )}
      </div>
    </div>
  )
}

/** Each pillar's two windows drawn to one scale: how long raw rows live, and
 *  how long the aggregate outlives them. Redrawn as the numbers are typed. */
function RetentionTimeline({ settings }: { settings: InstanceSettings }) {
  const t = useT()
  const tiers = RETENTION_PILLARS.map((pillar) => ({ pillar, ...resolveTier(settings.retention, pillar) }))
  const longest = Math.max(1, ...tiers.map((tier) => Math.max(tier.hot, tier.aggregated)))
  return (
    <figure className="retention-timeline" aria-label={t('settings.timeline')}>
      {tiers.map((tier) => (
        <div className="retention-line" key={tier.pillar}>
          <span className="retention-name">{t(`settings.pillar.${tier.pillar}`)}</span>
          <span className="retention-track">
            <span className="retention-aggregated" style={{ width: `${(tier.aggregated / longest) * 100}%` }} />
            <span className="retention-hot" style={{ width: `${(Math.min(tier.hot, tier.aggregated) / longest) * 100}%` }} />
          </span>
          <span className="retention-days num">{t('settings.timeline.days', { hot: tier.hot, aggregated: tier.aggregated })}</span>
        </div>
      ))}
      <figcaption className="retention-legend">
        <span className="retention-key retention-key-hot" /> {t('settings.timeline.hot')}
        <span className="retention-key retention-key-aggregated" /> {t('settings.timeline.aggregated')}
      </figcaption>
    </figure>
  )
}

export function Settings() {
  const t = useT()
  const { tn } = useI18n()
  const { can } = useAuth()
  const confirm = useConfirm()
  const [settings, setSettings] = useState<InstanceSettings | null>(null)
  const [saved, setSaved] = useState<InstanceSettings | null>(null)
  const [defaults, setDefaults] = useState<InstanceSettings | null>(null)
  const [lastChange, setLastChange] = useState<AuditEntry | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [applied, setApplied] = useState<string[] | null>(null)
  const [busy, setBusy] = useState(false)
  const mayAudit = can('audit:read')

  useEffect(() => {
    const controller = new AbortController()
    getSettings(controller.signal)
      .then((response) => {
        setSettings(response.settings)
        setSaved(response.settings)
        setDefaults(response.defaults ?? null)
        setError(null)
      })
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : t('settings.error.read'))
      })
    return () => controller.abort()
  }, [])

  // Who last changed the settings, and when: the first question after "why is
  // this number what it is". Only for someone who may read the audit log.
  useEffect(() => {
    if (!mayAudit) return
    const controller = new AbortController()
    getAudit({ action: 'PUT /api/v1/admin/settings', limit: 1 }, controller.signal)
      .then((answer) => setLastChange(answer.entries?.find((entry) => entry.status_code < 400) ?? null))
      .catch(() => {})
    return () => controller.abort()
  }, [mayAudit, saved])

  useFieldTarget(settings !== null)
  const changes = useMemo(() => (settings && saved ? settingChanges(saved, settings) : []), [settings, saved])

  async function onSave(event: FormEvent) {
    event.preventDefault()
    if (!settings || !saved || changes.length === 0) return
    const shrinks = retentionShrinks(saved.retention, settings.retention)
    const yes = await confirm({
      title: shrinks.length > 0 ? t('settings.confirm.shrinkTitle') : t('settings.confirm.title'),
      body: (
        <div className="settings-confirm">
          {shrinks.length > 0 && (
            <div className="settings-confirm-loss" role="alert">
              <p>{t('settings.confirm.shrinkBody')}</p>
              <ul>
                {shrinks.map((shrink) => (
                  <li key={`${shrink.pillar}-${shrink.half}`}>
                    {t(`settings.confirm.shrink.${shrink.half}`, { pillar: t(`settings.pillar.${shrink.pillar}`), from: shrink.from, to: shrink.to })}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <dl className="settings-diff">
            {changes.map((change) => (
              <div key={`${change.labelKey}-${change.pillar ?? ''}`}>
                <dt>
                  {t(change.labelKey)}
                  {change.pillar && ` · ${t(`settings.pillar.${change.pillar}`)}`}
                </dt>
                <dd>
                  <del>{change.from || '—'}</del> → <ins>{change.to || '—'}</ins>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      ),
      confirmLabel: shrinks.length > 0 ? t('settings.confirm.shrinkSave') : t('settings.save'),
      tone: shrinks.length > 0 ? 'danger' : 'default',
    })
    if (!yes) return
    setBusy(true)
    try {
      const response = await saveSettings(settings)
      setSettings(response.settings)
      setSaved(response.settings)
      setApplied(response.applied_to ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('settings.error.save'))
    } finally {
      setBusy(false)
    }
  }

  function edit(patch: Partial<InstanceSettings>) {
    setApplied(null)
    setSettings((current) => (current ? { ...current, ...patch } : current))
  }

  if (!settings || !saved) {
    return (
      <div className="admin-panel">
        {error ? (
          <p className="admin-error" role="alert">
            {error}
          </p>
        ) : (
          <p className="admin-empty">{t('settings.loading')}</p>
        )}
      </div>
    )
  }

  /** Whether a top-level field differs from what is saved, as the diff sees it. */
  const differs = (key: keyof InstanceSettings) => shown(settings[key]) !== shown(saved[key])
  /** A reset for a field that is not at its default; none without defaults. */
  const resetTo = (key: keyof InstanceSettings) =>
    defaults && shown(settings[key]) !== shown(defaults[key]) ? () => edit({ [key]: defaults[key] ?? '' }) : undefined

  const retention = settings.retention
  const savedRetention = saved.retention

  return (
    <>
      <form data-guard className="admin-panel settings-page" onSubmit={onSave}>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      {applied && applied.length > 0 && (
        <p className="admin-notice" role="status">
          {t('settings.applied', { tables: applied.join(', ') })}
        </p>
      )}
      {applied && applied.length === 0 && (
        <p className="admin-notice" role="status">
          {t('settings.saved')}
        </p>
      )}
      {lastChange && (
        <p className="admin-note settings-last">
          {t('settings.lastChange', { actor: lastChange.actor, when: formatRelative(lastChange.occurred_at) })}
        </p>
      )}

      <section className="settings-group" aria-labelledby="settings-instance">
        <h2 id="settings-instance" className="settings-group-title">{t('settings.group.instance')}</h2>
        <SettingRow label={t('settings.instanceName')} htmlFor="instance-name" hint={t('settings.hint.instanceName')} changed={differs('instance_name')} onReset={resetTo('instance_name')}>
          <input
            id="instance-name"
            type="text"
            required
            value={settings.instance_name}
            onChange={(event) => edit({ instance_name: event.target.value })}
          />
        </SettingRow>
        <SettingRow label={t('settings.defaultEnv')} htmlFor="default-env" hint={t('settings.hint.defaultEnv')} changed={differs('default_environment')} onReset={resetTo('default_environment')}>
          <input
            id="default-env"
            type="text"
            value={settings.default_environment}
            onChange={(event) => edit({ default_environment: event.target.value })}
          />
        </SettingRow>
        {/* The language of every channel at once: a channel's readers are a
            team, and the console keeps following each reader's own choice. */}
        <SettingRow label={t('settings.notifyLanguage')} labelId="notify-language" hint={t('settings.hint.notifyLanguage')} changed={differs('notification_language')} onReset={resetTo('notification_language')}>
          <Select
            label={t('settings.notifyLanguage')}
            labelledBy="notify-language"
            value={settings.notification_language ?? 'en'}
            onChange={(next) => edit({ notification_language: next })}
            options={LOCALES.map((code) => ({ value: code, label: LOCALE_NAMES[code] }))}
          />
        </SettingRow>
      </section>

      <section className="settings-group" aria-labelledby="settings-ingest">
        <h2 id="settings-ingest" className="settings-group-title">{t('settings.group.ingest')}</h2>
        <SettingRow label={t('settings.otlpHttp')} htmlFor="otlp-http" hint={t('settings.hint.otlpHttp')} changed={differs('otlp_http_endpoint')} onReset={resetTo('otlp_http_endpoint')}>
          <input
            id="otlp-http"
            type="text"
            placeholder="https://sirius.example.com:4318"
            value={settings.otlp_http_endpoint}
            onChange={(event) => edit({ otlp_http_endpoint: event.target.value })}
          />
        </SettingRow>
        <SettingRow label={t('settings.otlpGrpc')} htmlFor="otlp-grpc" hint={t('settings.hint.otlpGrpc')} changed={differs('otlp_grpc_endpoint')} onReset={resetTo('otlp_grpc_endpoint')}>
          <input
            id="otlp-grpc"
            type="text"
            placeholder="sirius.example.com:4317"
            value={settings.otlp_grpc_endpoint}
            onChange={(event) => edit({ otlp_grpc_endpoint: event.target.value })}
          />
        </SettingRow>
        <SettingRow label={t('settings.dataCollectors')} htmlFor="data-collectors" hint={t('settings.hint.dataCollectors')} changed={differs('data_collectors')} onReset={resetTo('data_collectors')}>
          <input
            id="data-collectors"
            type="text"
            placeholder="user.id, tenant.id, order.total"
            // Split and joined on the bare comma so typing round-trips exactly;
            // the server trims and drops the blanks.
            value={(settings.data_collectors ?? []).join(',')}
            onChange={(event) => edit({ data_collectors: event.target.value.split(',') })}
          />
        </SettingRow>
      </section>

      <section className="settings-group" aria-labelledby="settings-retention">
        <h2 id="settings-retention" className="settings-group-title">{t('settings.group.retention')}</h2>
        <RetentionTimeline settings={settings} />
        <SettingRow
          label={t('settings.rawDays')}
          htmlFor="raw-days"
          hint={t('settings.hint.rawDays')}
          changed={retention.raw_days !== savedRetention.raw_days}
          onReset={defaults && retention.raw_days !== defaults.retention.raw_days ? () => edit({ retention: { ...retention, raw_days: defaults.retention.raw_days } }) : undefined}
        >
          <input
            id="raw-days"
            type="number"
            min={1}
            max={3650}
            value={retention.raw_days}
            onChange={(event) => edit({ retention: { ...retention, raw_days: Number(event.target.value) } })}
          />
        </SettingRow>
        <SettingRow
          label={t('settings.rollupDays')}
          htmlFor="rollup-days"
          hint={t('settings.hint.rollupDays')}
          changed={retention.rollup_days !== savedRetention.rollup_days}
          onReset={
            defaults && retention.rollup_days !== defaults.retention.rollup_days
              ? () => edit({ retention: { ...retention, rollup_days: defaults.retention.rollup_days } })
              : undefined
          }
        >
          <input
            id="rollup-days"
            type="number"
            min={1}
            max={3650}
            value={retention.rollup_days}
            onChange={(event) => edit({ retention: { ...retention, rollup_days: Number(event.target.value) } })}
          />
        </SettingRow>

        <h3 className="admin-fields-title">{t('settings.perPillar')}</h3>
        <p className="admin-fields-hint">{t('settings.hint.perPillar')}</p>
        {RETENTION_PILLARS.map((pillar) => {
          const tier = retention.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
          const was = savedRetention.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
          const setTier = (next: Partial<PillarRetention>) =>
            edit({
              retention: {
                ...retention,
                pillars: {
                  ...emptyPillars,
                  ...retention.pillars,
                  [pillar]: { ...tier, ...next },
                },
              },
            })
          const overridden = tier.hot_days > 0 || tier.aggregated_days > 0

          return (
            <SettingRow
              key={pillar}
              label={t(`settings.pillar.${pillar}`)}
              hint={overridden ? undefined : t('settings.pillar.inherits')}
              changed={tier.hot_days !== was.hot_days || tier.aggregated_days !== was.aggregated_days}
              onReset={overridden ? () => setTier({ hot_days: 0, aggregated_days: 0 }) : undefined}
            >
              <div className="admin-tier">
                <label htmlFor={`${pillar}-hot`}>{t('settings.hot')}</label>
                <input
                  id={`${pillar}-hot`}
                  type="number"
                  min={0}
                  max={3650}
                  value={tier.hot_days}
                  onChange={(event) => setTier({ hot_days: Number(event.target.value) })}
                />
                <label htmlFor={`${pillar}-aggregated`}>{t('settings.aggregated')}</label>
                <input
                  id={`${pillar}-aggregated`}
                  type="number"
                  min={0}
                  max={3650}
                  value={tier.aggregated_days}
                  onChange={(event) => setTier({ aggregated_days: Number(event.target.value) })}
                />
              </div>
            </SettingRow>
          )
        })}
      </section>

      {/* Stays on screen while anything is unsaved, so the save is never a
          scroll away from the field that was changed. */}
      {changes.length > 0 && (
        <div className="unsaved-bar" role="region" aria-label={t('settings.unsaved.label')}>
          <span>{tn('settings.unsaved', changes.length)}</span>
          <div className="unsaved-bar-actions">
            <button type="button" className="button" onClick={() => setSettings(saved)}>
              {t('settings.discard')}
            </button>
            <button className="button button-primary" type="submit" disabled={busy}>
              {busy ? t('settings.saving') : t('settings.review')}
            </button>
          </div>
        </div>
      )}
      </form>
      <ConfigTransfer />
    </>
  )
}
