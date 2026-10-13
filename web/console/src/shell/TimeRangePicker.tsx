import { useEffect, useId, useRef, useState } from 'react'

import { useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import {
  MAX_RANGE_SECONDS,
  MIN_RANGE_SECONDS,
  RANGE_PRESETS,
  fromLocalInput,
  isAbsolute,
  resolveRange,
  toLocalInput,
} from '../lib/timeRange'

/*
 * The window, as one control.
 *
 * It was a dropdown of six presets, which answers "how are things now" and
 * nothing else. The other half of the job is a fixed stretch of the past —
 * "02:10 to 02:40 last night", "all of yesterday" — and the two steps either
 * side of it: the same width earlier or later, and the same moment zoomed out.
 * Those four are here, and a drag across any chart arrives at the same place
 * (see charts/TimeSeriesChart), so the window is one thing however it was set.
 */

export function TimeRangePicker() {
  const t = useT()
  const id = useId()
  const { range, setRangeId, setAbsolute } = useQueryState()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)

  const window = resolveRange(range)
  const [from, setFrom] = useState(toLocalInput(window.from))
  const [to, setTo] = useState(toLocalInput(window.to))
  const [error, setError] = useState<string | null>(null)

  // Opening shows what is being looked at now, not what was typed and
  // abandoned last time.
  useEffect(() => {
    if (!open) return
    const current = resolveRange(range)
    setFrom(toLocalInput(current.from))
    setTo(toLocalInput(current.to))
    setError(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  useEffect(() => {
    if (!open) return
    const onDown = (event: PointerEvent) => {
      if (root.current && !root.current.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('pointerdown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  const apply = (fromISO: string | null, toISO: string | null) => {
    if (!fromISO || !toISO) return setError(t('range.custom.invalid'))
    const seconds = (Date.parse(toISO) - Date.parse(fromISO)) / 1000
    if (seconds < MIN_RANGE_SECONDS) return setError(t('range.custom.tooShort'))
    if (seconds > MAX_RANGE_SECONDS) return setError(t('range.custom.tooLong'))
    setAbsolute(fromISO, toISO)
    setOpen(false)
  }

  const day = (offsetDays: number) => {
    const start = new Date()
    start.setHours(0, 0, 0, 0)
    start.setDate(start.getDate() - offsetDays)
    const end = new Date(start)
    end.setDate(end.getDate() + 1)
    // Today ends now: the API answers nothing about the future, and a chart
    // that is two-thirds empty space reads as an outage.
    const stop = end.getTime() > Date.now() ? new Date() : end
    apply(start.toISOString(), stop.toISOString())
  }

  /* Earlier, later, wider: the same window moved, as an absolute range —
     a relative one cannot be "the 15 minutes before". */
  const shift = (direction: -1 | 1) => {
    const width = Date.parse(window.to) - Date.parse(window.from)
    const nextTo = Math.min(Date.parse(window.to) + direction * width, Date.now())
    setAbsolute(new Date(nextTo - width).toISOString(), new Date(nextTo).toISOString())
  }
  const zoomOut = () => {
    const width = Date.parse(window.to) - Date.parse(window.from)
    const wider = Math.min(width * 2, MAX_RANGE_SECONDS * 1000)
    const centre = (Date.parse(window.to) + Date.parse(window.from)) / 2
    const end = Math.min(centre + wider / 2, Date.now())
    setAbsolute(new Date(end - wider).toISOString(), new Date(end).toISOString())
  }
  const atNow = Date.now() - Date.parse(window.to) < 60_000

  return (
    <div className="range-picker" ref={root}>
      <div className="range-group">
        <button
          type="button"
          className="range-step"
          onClick={() => shift(-1)}
          aria-label={t('range.earlier')}
          title={t('range.earlier')}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M10 3.5L5.5 8l4.5 4.5" />
          </svg>
        </button>
        <button
          type="button"
          className={isAbsolute(range) ? 'range-trigger range-trigger-fixed' : 'range-trigger'}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={`${id}-panel`}
          onClick={() => setOpen((value) => !value)}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <circle cx="8" cy="8" r="5.8" />
            <path d="M8 4.6V8l2.4 1.6" />
          </svg>
          <span className="range-label">{range.label}</span>
          <svg className="range-caret" viewBox="0 0 16 16" aria-hidden="true">
            <path d="M4.5 6.5L8 10l3.5-3.5" />
          </svg>
        </button>
        <button
          type="button"
          className="range-step"
          onClick={() => shift(1)}
          disabled={atNow}
          aria-label={t('range.later')}
          title={t('range.later')}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M6 3.5L10.5 8 6 12.5" />
          </svg>
        </button>
        <button type="button" className="range-step" onClick={zoomOut} aria-label={t('range.zoomOut')} title={t('range.zoomOut')}>
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <circle cx="7" cy="7" r="4.6" />
            <path d="M4.8 7h4.4M10.4 10.4L14 14" />
          </svg>
        </button>
      </div>

      {open && (
        <div className="range-panel" id={`${id}-panel`} role="dialog" aria-label={t('shell.window')}>
          <section className="range-quick">
            <h3>{t('range.quick')}</h3>
            <ul>
              {RANGE_PRESETS.map((preset) => (
                <li key={preset.id}>
                  <button
                    type="button"
                    className={preset.id === range.id ? 'range-option is-current' : 'range-option'}
                    onClick={() => {
                      setRangeId(preset.id)
                      setOpen(false)
                    }}
                  >
                    {t(`range.${preset.id}`)}
                  </button>
                </li>
              ))}
            </ul>
          </section>

          <form
            className="range-custom"
            onSubmit={(event) => {
              event.preventDefault()
              apply(fromLocalInput(from), fromLocalInput(to))
            }}
          >
            <h3>{t('range.custom')}</h3>
            <div className="range-days">
              <button type="button" className="range-chip" onClick={() => day(0)}>
                {t('range.today')}
              </button>
              <button type="button" className="range-chip" onClick={() => day(1)}>
                {t('range.yesterday')}
              </button>
              <button type="button" className="range-chip" onClick={() => day(2)}>
                {t('range.dayBefore')}
              </button>
            </div>
            <label className="range-field">
              <span>{t('range.from')}</span>
              <input type="datetime-local" value={from} max={toLocalInput(new Date())} onChange={(e) => setFrom(e.target.value)} />
            </label>
            <label className="range-field">
              <span>{t('range.to')}</span>
              <input type="datetime-local" value={to} max={toLocalInput(new Date())} onChange={(e) => setTo(e.target.value)} />
            </label>
            {error && (
              <p className="range-error" role="alert">
                {error}
              </p>
            )}
            <p className="range-hint">{t('range.custom.hint')}</p>
            <button type="submit" className="button button-primary">
              {t('range.apply')}
            </button>
          </form>
        </div>
      )}
    </div>
  )
}
