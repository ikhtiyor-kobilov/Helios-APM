import { useState } from 'react'

import { ApiError, getDiagnosticSessions, startDiagnosticSession, stopDiagnosticSession } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { formatClock } from '../lib/format'
import { SelectField } from '../ui/Field'
import { useToast } from '../ui/Toast'

/*
 * A diagnostic session for one transaction: keep every trace of it for a
 * while, whatever the sampler's budget says.
 *
 * It lives on the transaction's own page because that is where somebody
 * chasing a complaint about it already is, and the trace they need is an
 * ordinary-looking one the sampler's coin would drop. A running session says
 * until when, so nobody wonders whether it is still on; with sampling off the
 * page says a session would change nothing instead of offering a button that
 * cannot make a difference.
 */

const MINUTES = [15, 30, 60] as const

export function DiagnosticSession({ service, transaction, mayEdit }: { service: string; transaction: string; mayEdit: boolean }) {
  const t = useT()
  const toast = useToast()
  const [minutes, setMinutes] = useState('15')
  const [busy, setBusy] = useState(false)
  // Refreshed every half minute, so a session that ended on its own stops
  // saying it runs without a reload.
  const loaded = useResource((signal) => getDiagnosticSessions(signal), [], 30_000)

  if (!loaded.data) return null
  const now = Date.now()
  const running = (loaded.data.sessions ?? []).find(
    (s) => s.service === service && s.transaction === transaction && new Date(s.ends_at).getTime() > now,
  )

  async function start() {
    setBusy(true)
    try {
      await startDiagnosticSession({ service, transaction, minutes: Number(minutes) })
      loaded.reload()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('diag.error'))
    } finally {
      setBusy(false)
    }
  }

  async function stop(id: number) {
    setBusy(true)
    try {
      await stopDiagnosticSession(id)
      loaded.reload()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('diag.error'))
    } finally {
      setBusy(false)
    }
  }

  if (running) {
    return (
      <div className="tx-diag is-running" role="status">
        <span className="tx-diag-dot" aria-hidden="true" />
        <span>{t('diag.running', { until: formatClock(running.ends_at) })}</span>
        {mayEdit && (
          <button type="button" className="button" disabled={busy} onClick={() => void stop(running.id)}>
            {t('diag.stop')}
          </button>
        )}
      </div>
    )
  }
  if (!loaded.data.sampling) {
    return <p className="tx-diag cell-sub">{t('diag.unsampled')}</p>
  }
  if (!mayEdit) return null
  return (
    <div className="tx-diag">
      <span className="cell-sub">{t('diag.hint')}</span>
      <SelectField
        label={t('diag.minutes')}
        value={minutes}
        onChange={setMinutes}
        options={MINUTES.map((m) => ({ value: String(m), label: t('diag.minutes.n', { count: m }) }))}
      />
      <button type="button" className="button" disabled={busy} onClick={() => void start()}>
        {t('diag.start')}
      </button>
    </div>
  )
}
