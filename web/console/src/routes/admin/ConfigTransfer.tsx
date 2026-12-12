import { useState } from 'react'
import type { ChangeEvent } from 'react'

import { useAuth } from '../../auth/AuthProvider'
import { useI18n } from '../../i18n/I18nProvider'
import { ApiError, createAlertRule, getAlertRules, getChannels, getPolicies, getSettings, savePolicy, updateAlertRule } from '../../lib/api'
import { useToast } from '../../ui/Toast'
import { buildExport, parseConfig, planImport } from './configTransfer'
import type { Current, Plan } from './configTransfer'

/*
 * Download the instance's alerting as a file; read one back with a plan of
 * what it would change before anything is written. See configTransfer.ts for
 * what travels and why import stops at rules and policies.
 */

async function readCurrent(withSettings: boolean): Promise<Current> {
  const [rules, policies, channels, settings] = await Promise.all([
    getAlertRules(),
    getPolicies(),
    getChannels(),
    withSettings ? getSettings().then((response) => response.settings) : Promise.resolve(null),
  ])
  return { rules: rules.rules ?? [], policies: policies.policies ?? [], channels: channels.channels ?? [], settings }
}

export function ConfigTransfer() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const toast = useToast()
  const [plan, setPlan] = useState<{ plan: Plan; current: Current } | null>(null)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)

  if (!can('alerts:read') || !can('channels:read')) return null
  const mayImport = can('alerts:write')

  async function download() {
    setBusy(true)
    try {
      const file = buildExport(await readCurrent(can('settings:read')), new Date())
      const blob = new Blob([JSON.stringify(file, null, 2) + '\n'], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = `helios-config-${file.exported_at.slice(0, 10)}.json`
      link.click()
      URL.revokeObjectURL(url)
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('config.error.read'))
    } finally {
      setBusy(false)
    }
  }

  async function read(event: ChangeEvent<HTMLInputElement>) {
    const chosen = event.target.files?.[0]
    event.target.value = ''
    if (!chosen) return
    setProblem(null)
    setPlan(null)
    const file = parseConfig(await chosen.text())
    if (typeof file === 'string') {
      setProblem(t(file))
      return
    }
    try {
      const current = await readCurrent(false)
      setPlan({ plan: planImport(file, current), current })
    } catch (failure) {
      setProblem(failure instanceof ApiError ? failure.message : t('config.error.read'))
    }
  }

  async function apply() {
    if (!plan) return
    setBusy(true)
    // One at a time, in file order: a refusal names the step it stopped at,
    // and everything before it stays written — as a hand edit would.
    let written = 0
    try {
      for (const step of plan.plan.steps) {
        if (step.action === 'same') continue
        if (step.kind === 'rule') {
          await (step.id === null ? createAlertRule(step.input) : updateAlertRule(step.id, step.input))
        } else {
          await savePolicy(step.id, step.input)
        }
        written += 1
      }
      toast.ok(tn('config.applied', written))
      setPlan(null)
    } catch (failure) {
      const reason = failure instanceof ApiError ? failure.message : t('config.error.write')
      setProblem(t('config.stopped', { count: written, reason }))
    } finally {
      setBusy(false)
    }
  }

  const changes = plan?.plan.steps.filter((step) => step.action !== 'same') ?? []

  return (
    <section className="admin-panel config-transfer" aria-labelledby="config-title">
      <h2 id="config-title" className="account-page-heading">
        {t('config.title')}
      </h2>
      <p className="admin-note">{t('config.note')}</p>
      <div className="config-actions">
        <button type="button" className="button" disabled={busy} onClick={() => void download()}>
          {t('config.export')}
        </button>
        {mayImport && (
          <label className="button config-file">
            {t('config.import')}
            <input type="file" accept="application/json,.json" className="visually-hidden" onChange={(event) => void read(event)} />
          </label>
        )}
      </div>

      {problem && (
        <p className="admin-error" role="alert">
          {problem}
        </p>
      )}

      {plan && (
        <div className="config-plan" role="region" aria-label={t('config.plan')}>
          {plan.plan.missingChannels.length > 0 ? (
            <p className="admin-error" role="alert">
              {t('config.missing', { names: plan.plan.missingChannels.join(', ') })}
            </p>
          ) : changes.length === 0 ? (
            <p className="admin-note">✓ {t('config.nothing')}</p>
          ) : (
            <>
              <ul className="config-steps">
                {changes.map((step, index) => (
                  <li key={index}>
                    <span className={`config-action config-action-${step.action}`}>{t(`config.action.${step.action}`)}</span>{' '}
                    <span className="cell-sub">{t(`config.kind.${step.kind}`)}</span> {step.name}
                  </li>
                ))}
              </ul>
              <div className="config-actions">
                <button type="button" className="button" onClick={() => setPlan(null)}>
                  {t('common.cancel')}
                </button>
                <button type="button" className="button button-primary" disabled={busy} onClick={() => void apply()}>
                  {tn('config.apply', changes.length)}
                </button>
              </div>
            </>
          )}
        </div>
      )}
    </section>
  )
}
