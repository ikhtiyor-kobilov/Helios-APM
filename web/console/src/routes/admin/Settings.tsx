import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, RETENTION_PILLARS, getSettings, saveSettings } from '../../lib/api'
import type { InstanceSettings, PillarRetention, PillarRetentions } from '../../lib/api'
import './admin.css'

/*
 * Instance settings.
 *
 * The two endpoints are the ones quick setup hands to strangers, so they are
 * settings rather than something derived from the listen address: the address
 * HELIOS binds is almost never the address a service on another host reaches it
 * by. Retention is here because it is expensive to get wrong in a restart loop,
 * and because a number that never reaches the storage engine is a number an
 * operator believes while the disk fills anyway.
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

export function Settings() {
  const [settings, setSettings] = useState<InstanceSettings | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [applied, setApplied] = useState<string[] | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    getSettings(controller.signal)
      .then((response) => {
        setSettings(response.settings)
        setError(null)
      })
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : 'The settings could not be read.')
      })
    return () => controller.abort()
  }, [])

  async function onSave(event: FormEvent) {
    event.preventDefault()
    if (!settings) return
    setBusy(true)
    try {
      const response = await saveSettings(settings)
      setSettings(response.settings)
      setApplied(response.applied_to ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The settings could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  function edit(patch: Partial<InstanceSettings>) {
    setSettings((current) => (current ? { ...current, ...patch } : current))
  }

  if (!settings) {
    return (
      <div className="admin-panel">
        {error ? (
          <p className="admin-error" role="alert">
            {error}
          </p>
        ) : (
          <p className="admin-empty">Reading the settings…</p>
        )}
      </div>
    )
  }

  return (
    <form className="admin-panel" onSubmit={onSave}>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      {applied && applied.length > 0 && (
        <p className="admin-notice" role="status">
          Retention applied to {applied.join(', ')}. Existing data is removed by the
          next background merge, not instantly.
        </p>
      )}
      {applied && applied.length === 0 && (
        <p className="admin-notice" role="status">
          Saved.
        </p>
      )}

      <div className="admin-fields">
        <label htmlFor="instance-name">Instance name</label>
        <input
          id="instance-name"
          type="text"
          required
          value={settings.instance_name}
          onChange={(event) => edit({ instance_name: event.target.value })}
        />

        <label htmlFor="otlp-http">OTLP HTTP endpoint</label>
        <input
          id="otlp-http"
          type="text"
          placeholder="https://helios.example.com:4318"
          value={settings.otlp_http_endpoint}
          onChange={(event) => edit({ otlp_http_endpoint: event.target.value })}
        />
        <p className="admin-fields-hint">
          What quick setup writes into every snippet. It must be reachable from
          where the services run, not from this browser.
        </p>

        <label htmlFor="otlp-grpc">OTLP gRPC endpoint</label>
        <input
          id="otlp-grpc"
          type="text"
          placeholder="helios.example.com:4317"
          value={settings.otlp_grpc_endpoint}
          onChange={(event) => edit({ otlp_grpc_endpoint: event.target.value })}
        />
        <p className="admin-fields-hint">A host and port, with no scheme.</p>

        <label htmlFor="default-env">Default environment</label>
        <input
          id="default-env"
          type="text"
          value={settings.default_environment}
          onChange={(event) => edit({ default_environment: event.target.value })}
        />

        <label htmlFor="raw-days">Raw span retention (days)</label>
        <input
          id="raw-days"
          type="number"
          min={1}
          max={3650}
          value={settings.retention.raw_days}
          onChange={(event) =>
            edit({ retention: { ...settings.retention, raw_days: Number(event.target.value) } })
          }
        />
        <p className="admin-fields-hint">
          Raw spans are the bulk of the disk. Saving this rewrites the storage
          TTL, so the change is real rather than recorded.
        </p>

        <label htmlFor="rollup-days">Rollup retention (days)</label>
        <input
          id="rollup-days"
          type="number"
          min={1}
          max={3650}
          value={settings.retention.rollup_days}
          onChange={(event) =>
            edit({ retention: { ...settings.retention, rollup_days: Number(event.target.value) } })
          }
        />
        <p className="admin-fields-hint">
          The per-minute rollups draw every chart and are small enough to keep
          for months.
        </p>
      </div>

      <div className="admin-fields">
        <h2 className="admin-fields-title">Per-pillar retention</h2>
        <p className="admin-fields-hint">
          A day of spans and a day of metric points differ by an order of
          magnitude in cost. Leave a box at 0 to keep the defaults above; the
          two halves fall back separately, so shortening the hot window for one
          pillar does not restate its rollup.
        </p>

        {RETENTION_PILLARS.map((pillar) => {
          const tier = settings.retention.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
          const setTier = (next: Partial<PillarRetention>) =>
            edit({
              retention: {
                ...settings.retention,
                pillars: {
                  ...emptyPillars,
                  ...settings.retention.pillars,
                  [pillar]: { ...tier, ...next },
                },
              },
            })

          return (
            <div className="admin-tier" key={pillar}>
              <span className="admin-tier-name">{pillar}</span>
              <label htmlFor={`${pillar}-hot`}>Hot (days)</label>
              <input
                id={`${pillar}-hot`}
                type="number"
                min={0}
                max={3650}
                value={tier.hot_days}
                onChange={(event) => setTier({ hot_days: Number(event.target.value) })}
              />
              <label htmlFor={`${pillar}-aggregated`}>Aggregated (days)</label>
              <input
                id={`${pillar}-aggregated`}
                type="number"
                min={0}
                max={3650}
                value={tier.aggregated_days}
                onChange={(event) => setTier({ aggregated_days: Number(event.target.value) })}
              />
            </div>
          )
        })}
      </div>

      <div className="admin-actions">
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Saving…' : 'Save settings'}
        </button>
      </div>
    </form>
  )
}
