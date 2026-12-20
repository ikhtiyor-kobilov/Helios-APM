import { useEffect, useId, useState } from 'react'

import { useQueryState } from '../state/query'
import { getChanges, getIncidents } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { formatRelative } from '../lib/format'
import { ruleTitle } from '../lib/ruleTitle'
import { RANGE_PRESETS, formatSpan, isAbsolute, resolveRange } from '../lib/timeRange'

/*
 * Time travel: the window, dragged through the past.
 *
 * The picker's earlier/later step one window at a time; a post-mortem wants
 * to sweep a whole night and stop where the map turns red. The slider moves
 * the window's end, keeps its width, and lands as the same absolute range a
 * chart drag makes — so every page follows without knowing this exists.
 * Incidents and deploys sit on the track as marks to jump to.
 */

/** How far back the track reaches for a window this wide, or null when the
 *  window is too wide to slide inside the API's retention. */
export function scrubSpan(windowSeconds: number): number | null {
  if (windowSeconds <= 6 * 3600) return 24 * 3600
  if (windowSeconds <= 2 * 86400) return 7 * 86400
  return null
}

/** The window of `width` seconds ending `offset` seconds before now. */
export function scrubWindow(width: number, offset: number, now: number): { from: string; to: string } {
  const to = now - offset * 1000
  return { from: new Date(to - width * 1000).toISOString(), to: new Date(to).toISOString() }
}

/** The preset nearest a width: where "Live" returns a slid window to. */
export function livePreset(width: number): string {
  return RANGE_PRESETS.reduce((best, p) => (Math.abs(p.seconds - width) < Math.abs(best.seconds - width) ? p : best)).id
}

/** A drag fires on every pixel; the pages refetch once it rests. */
const settleMs = 450
const maxMarks = 60

interface Mark {
  key: string
  at: number
  kind: 'incident' | 'change'
  label: string
}

export function TimeScrubber() {
  const { t } = useI18n()
  const id = useId()
  const { range, env, setAbsolute, setRangeId } = useQueryState()
  const width = range.seconds
  const span = scrubSpan(width) ?? 24 * 3600
  const window = resolveRange(range)
  const fixedOffset = isAbsolute(range) ? Math.max(0, Math.round((Date.now() - Date.parse(window.to)) / 1000)) : 0
  const [offset, setOffset] = useState(fixedOffset)

  // The URL wins whenever it moves for another reason (a preset, a chart drag).
  useEffect(() => setOffset(fixedOffset), [range.id]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (offset === fixedOffset) return
    const timer = setTimeout(() => {
      if (offset === 0) return setRangeId(livePreset(width))
      const next = scrubWindow(width, offset, Date.now())
      setAbsolute(next.from, next.to)
    }, settleMs)
    return () => clearTimeout(timer)
  }, [offset]) // eslint-disable-line react-hooks/exhaustive-deps

  // Asked once per span, not per slide: the marks do not move with the window.
  const spanKey = `${span}:${env}`
  const incidents = useResource((signal) => getIncidents({ limit: 200 }, signal), [spanKey])
  const changes = useResource((signal) => {
    const to = new Date()
    return getChanges(
      { from: new Date(to.getTime() - span * 1000).toISOString(), to: to.toISOString(), limit: 200, ...(env ? { env } : {}) },
      signal,
    )
  }, [spanKey])

  const now = Date.now()
  const marks: Mark[] = [
    ...(incidents.data?.incidents ?? []).map((i) => ({
      key: `i${i.id}`,
      at: Date.parse(i.started_at),
      kind: 'incident' as const,
      label: ruleTitle(t, i.title),
    })),
    ...(changes.data?.changes ?? []).map((c) => ({
      key: `c${c.id}`,
      at: Date.parse(c.occurred_at),
      kind: 'change' as const,
      label: [c.service, c.kind, c.version].filter(Boolean).join(' · '),
    })),
  ]
    .filter((m) => Number.isFinite(m.at) && now - m.at <= span * 1000 && m.at <= now)
    .slice(0, maxMarks)

  // A mark puts its moment in the middle of the window, so the before and
  // the after are both on screen.
  const jump = (at: number) => setOffset(Math.max(0, Math.min(span, Math.round((now - at) / 1000 - width / 2))))

  const shown = scrubWindow(width, offset, now)
  const step = Math.max(60, Math.round(width / 3))

  return (
    <div className="scrubber" role="group" aria-labelledby={`${id}-label`}>
      <span className="control-label" id={`${id}-label`}>
        {t('shell.rewind')}
      </span>
      <div className="scrubber-track">
        <input
          type="range"
          className="scrubber-range"
          // Right is now, as on every time axis in the console.
          min={-span}
          max={0}
          step={step}
          value={-offset}
          onChange={(event) => setOffset(-Number(event.target.value))}
          aria-labelledby={`${id}-label`}
          aria-valuetext={formatSpan(shown.from, shown.to)}
        />
        <div className="scrubber-marks">
          {marks.map((m) => (
            <button
              key={m.key}
              type="button"
              className={`scrubber-mark is-${m.kind}`}
              style={{ left: `${100 - ((now - m.at) / (span * 1000)) * 100}%` }}
              onClick={() => jump(m.at)}
              title={`${m.label} — ${formatRelative(new Date(m.at))}`}
              aria-label={`${t(`shell.rewind.${m.kind}`)}: ${m.label}, ${formatRelative(new Date(m.at))}`}
            />
          ))}
        </div>
      </div>
      <output className="scrubber-at num">
        {offset === 0 ? t('shell.rewind.now') : formatSpan(shown.from, shown.to)}
      </output>
      <button type="button" className="button" onClick={() => setOffset(0)} disabled={offset === 0}>
        {t('shell.rewind.live')}
      </button>
    </div>
  )
}
