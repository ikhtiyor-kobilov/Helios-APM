import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'

import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { ApiError, createSilence, getRegistry } from '../lib/api'
import { displayZone } from '../lib/clock'
import { toLocalInput } from '../lib/timeRange'
import { SelectField } from '../ui/Field'
import { Switch } from '../ui/Switch'

/*
 * A planned outage: a service stopped on purpose — a practice lab put away for
 * the night, a database migration — for which no incident should open.
 *
 * It is a silence with `maintenance` set (internal/alerting/silence.go), so it
 * is listed, lifted and matched like every other silence; the difference is
 * that the rules it covers are held rather than only kept quiet. A one-off
 * window is from–to; a weekly one also names the days and the hours, which
 * are read in this reader's zone and sent with it, because the API's
 * container keeps UTC.
 */

/** Monday first: that is how a week is laid out where this console is read. */
const WEEK = [1, 2, 3, 4, 5, 6, 0]

export function MaintenanceForm({ onDone, onCancel }: { onDone: () => void; onCancel: () => void }) {
  const { t, locale } = useI18n()
  const now = useMemo(() => new Date(), [])
  const [reason, setReason] = useState('')
  const [service, setService] = useState('')
  const [from, setFrom] = useState(() => toLocalInput(now))
  const [to, setTo] = useState(() => toLocalInput(new Date(now.getTime() + 8 * 3600_000)))
  const [weekly, setWeekly] = useState(false)
  const [days, setDays] = useState<number[]>([1, 2, 3, 4, 5])
  const [dailyStart, setDailyStart] = useState('22:00')
  const [dailyEnd, setDailyEnd] = useState('08:00')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // Suggestions only: a reader without services:read still types the name.
  const registry = useResource((signal) => getRegistry({ signal }).catch(() => null), [])
  const names = useMemo(
    () => [...new Set((registry.data?.services ?? []).map((entry) => entry.service))].sort(),
    [registry.data],
  )
  const zone = displayZone() ?? Intl.DateTimeFormat().resolvedOptions().timeZone
  const dayName = useMemo(() => {
    const format = new Intl.DateTimeFormat(locale, { weekday: 'short', timeZone: 'UTC' })
    // 2026-12-20 was a Sunday: day d of the week is d days after it.
    return (day: number) => format.format(new Date(Date.UTC(2026, 11, 20 + day)))
  }, [locale])

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (weekly && days.length === 0) {
      setError(t('maintenance.days.none'))
      return
    }
    setBusy(true)
    try {
      await createSilence({
        reason: reason.trim(),
        ...(service.trim() ? { service: service.trim() } : {}),
        starts_at: new Date(from).toISOString(),
        ends_at: new Date(to).toISOString(),
        maintenance: true,
        ...(weekly
          ? { recurrence: 'weekly' as const, weekdays: days, daily_start: dailyStart, daily_end: dailyEnd, time_zone: zone }
          : {}),
      })
      onDone()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('maintenance.failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form data-guard className="maintenance-form" onSubmit={(event) => void submit(event)}>
      <p className="admin-note">{t('maintenance.note')}</p>
      <div className="maintenance-row">
        <label className="field field-stacked">
          <span className="field-label">{t('maintenance.reason')}</span>
          <input required value={reason} onChange={(event) => setReason(event.target.value)} />
        </label>
        {/* The console's own dropdown where the registry can be read; a
            reader without services:read types the name. */}
        {names.length > 0 ? (
          <SelectField
            layout="stacked"
            label={t('maintenance.service')}
            value={service}
            onChange={setService}
            searchable
            options={[{ value: '', label: t('maintenance.service.all') }, ...names.map((name) => ({ value: name, label: name }))]}
          />
        ) : (
          <label className="field field-stacked">
            <span className="field-label">{t('maintenance.service')}</span>
            <input value={service} onChange={(event) => setService(event.target.value)} placeholder={t('maintenance.service.all')} />
          </label>
        )}
      </div>
      <div className="maintenance-row">
        <label className="field field-stacked">
          <span className="field-label">{t('maintenance.from')}</span>
          <input type="datetime-local" required value={from} onChange={(event) => setFrom(event.target.value)} />
        </label>
        <label className="field field-stacked">
          <span className="field-label">{weekly ? t('maintenance.until') : t('maintenance.to')}</span>
          <input type="datetime-local" required value={to} min={from} onChange={(event) => setTo(event.target.value)} />
        </label>
      </div>
      <Switch label={t('maintenance.weekly')} hint={t('maintenance.weekly.hint')} checked={weekly} onChange={setWeekly} />
      {weekly && (
        <fieldset className="maintenance-week">
          <legend>{t('maintenance.days')}</legend>
          <div className="maintenance-days">
            {WEEK.map((day) => (
              <label key={day} className="maintenance-day">
                <input
                  type="checkbox"
                  checked={days.includes(day)}
                  onChange={(event) => setDays(event.target.checked ? [...days, day] : days.filter((d) => d !== day))}
                />
                {dayName(day)}
              </label>
            ))}
          </div>
          <div className="maintenance-row">
            <label className="field field-stacked">
              <span className="field-label">{t('maintenance.dailyStart')}</span>
              <input type="time" required value={dailyStart} onChange={(event) => setDailyStart(event.target.value)} />
            </label>
            <label className="field field-stacked">
              <span className="field-label">{t('maintenance.dailyEnd')}</span>
              <input type="time" required value={dailyEnd} onChange={(event) => setDailyEnd(event.target.value)} />
            </label>
          </div>
          <p className="admin-note">{t('maintenance.zone', { zone })}</p>
        </fieldset>
      )}
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      <div className="maintenance-actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {busy ? t('maintenance.saving') : t('maintenance.save')}
        </button>
        <button type="button" className="button" onClick={onCancel}>
          {t('incidents.cancel')}
        </button>
      </div>
    </form>
  )
}
