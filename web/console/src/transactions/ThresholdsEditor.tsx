import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, deleteTransactionThresholds, setTransactionThresholds } from '../lib/api'
import type { TransactionHealth } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { formatDurationNs } from '../lib/format'
import { Panel, Pill } from '../ui/primitives'
import { useToast } from '../ui/Toast'

/*
 * A transaction's slow, very slow and stall thresholds: what they are now and
 * where they came from, and — for somebody who may write — fixed ones in their
 * place, or back to the baseline.
 *
 * The form starts from the thresholds in force, so setting fixed ones is
 * usually nudging three numbers rather than inventing them.
 */
export function ThresholdsEditor({
  service,
  name,
  health,
  mayEdit,
  onChange,
}: {
  service: string
  name: string
  health: TransactionHealth | undefined
  mayEdit: boolean
  onChange: () => void
}) {
  const t = useT()
  const toast = useToast()
  const ms = (ns: number | undefined) => (ns ? String(Math.round(ns / 1e6)) : '')
  const [slow, setSlow] = useState('')
  const [verySlow, setVerySlow] = useState('')
  const [stalled, setStalled] = useState('')
  const [busy, setBusy] = useState(false)

  // Re-seeded when the thresholds in force change (a save, or a refresh), but
  // not while somebody is typing over them.
  const seed = `${health?.slow_ns}:${health?.very_slow_ns}:${health?.stalled_ns}`
  useEffect(() => {
    setSlow(ms(health?.slow_ns))
    setVerySlow(ms(health?.very_slow_ns))
    setStalled(ms(health?.stalled_ns))
  }, [seed])

  const fixed = health?.static === true

  async function save(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await setTransactionThresholds({
        service,
        name,
        slow_ms: Number(slow),
        very_slow_ms: Number(verySlow),
        stalled_ms: Number(stalled),
      })
      toast.ok(t('txth.saved'))
      onChange()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('txth.error'))
    } finally {
      setBusy(false)
    }
  }

  async function reset() {
    setBusy(true)
    // The values in force, so the toast can put them back.
    const was = { service, name, slow_ms: Number(ms(health?.slow_ns)), very_slow_ms: Number(ms(health?.very_slow_ns)), stalled_ms: Number(ms(health?.stalled_ns)) }
    try {
      await deleteTransactionThresholds(service, name)
      toast.ok(t('txth.reset.done'), {
        label: t('common.undo'),
        run: () => void setTransactionThresholds(was).then(onChange, () => toast.error(t('txth.error'))),
      })
      onChange()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('txth.error'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel
      title={t('txth.title')}
      subtitle={fixed ? t('txth.hint.static') : t('txth.hint.baseline')}
      actions={<Pill>{fixed ? t('txth.mode.static') : t('txth.mode.baseline')}</Pill>}
    >
      <dl className="txth-now">
        {(
          [
            ['txth.slow', health?.slow_ns, 'slow'],
            ['txth.verySlow', health?.very_slow_ns, 'very-slow'],
            ['txth.stalled', health?.stalled_ns, 'stalled'],
          ] as const
        ).map(([key, ns, tone]) => (
          <div key={key} className={`txth-step txth-${tone}`}>
            <dt>{t(key)}</dt>
            <dd className="num">{ns ? formatDurationNs(ns) : '—'}</dd>
          </div>
        ))}
      </dl>

      {mayEdit && (
        <form data-guard className="txth-form" onSubmit={(event) => void save(event)}>
          {(
            [
              ['txth.slow', slow, setSlow],
              ['txth.verySlow', verySlow, setVerySlow],
              ['txth.stalled', stalled, setStalled],
            ] as const
          ).map(([key, value, set]) => (
            <label key={key} className="txth-field">
              <span>{t(key)}</span>
              <span className="txth-input">
                <input
                  type="number"
                  required
                  min={1}
                  max={600000}
                  step={1}
                  inputMode="numeric"
                  value={value}
                  onChange={(event) => set(event.target.value)}
                />
                <span aria-hidden="true">{t('txth.ms')}</span>
              </span>
            </label>
          ))}
          <button type="submit" className="button button-primary" disabled={busy}>
            {t('txth.save')}
          </button>
          {fixed && (
            <button type="button" className="button" disabled={busy} onClick={() => void reset()}>
              {t('txth.reset')}
            </button>
          )}
        </form>
      )}
    </Panel>
  )
}
