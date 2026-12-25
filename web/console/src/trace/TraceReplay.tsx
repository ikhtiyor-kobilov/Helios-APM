import { useEffect, useMemo, useRef, useState } from 'react'

import { formatDurationNs } from '../lib/format'
import { frameAt, marksFor, replayStops } from './replay'
import type { ReplayMark } from './replay'
import type { Waterfall } from './waterfall'
import './replay.css'
import { useT } from '../i18n/I18nProvider'

/*
 * Trace replay.
 *
 * The waterfall answers "what did this trace look like"; this answers "what
 * had happened yet" — what was still running when the gateway gave up, and
 * which failure came first. It steps through the moments something started or
 * ended rather than an even tick, because a fixed frame rate over a trace
 * whose work is in its first 40ms is mostly frames of nothing.
 *
 * Playing is a real-time walk of those stops at a fixed cadence, not a
 * proportional playback of the trace's own duration: a forty-second trace
 * played to scale is not a feature, and a 3ms one played to scale is a flash.
 */

const STEP_MS = 550

export interface TraceReplayProps {
  waterfall: Waterfall
  /** Where the investigation says the failure started, when this trace is
   *  opened from an incident. Both are optional: a trace opened from search
   *  has no investigation behind it and still replays. */
  firstBadSpanID?: string
  firstBadService?: string
  rootCauseService?: string
  /** Reports the cursor so the waterfall beside this can dim what has not
   *  happened yet. */
  onCursor?: (cursorNs: number | null) => void
  onSelect?: (spanID: string) => void
}

export function TraceReplay({
  waterfall,
  firstBadSpanID,
  firstBadService,
  rootCauseService,
  onCursor,
  onSelect,
}: TraceReplayProps) {
  const t = useT()
  const stops = useMemo(() => replayStops(waterfall), [waterfall])
  const marks = useMemo(
    () =>
      marksFor(waterfall, {
        ...(firstBadSpanID ? { firstBadSpanID } : {}),
        ...(firstBadService ? { firstBadService } : {}),
        ...(rootCauseService ? { rootCauseService } : {}),
      }),
    [waterfall, firstBadSpanID, firstBadService, rootCauseService],
  )

  const [index, setIndex] = useState(stops.length - 1)
  const [playing, setPlaying] = useState(false)
  const cursorNs = stops[Math.min(index, stops.length - 1)] ?? 0

  // The cursor is reported up, not read down: the waterfall does not own it,
  // and two components each holding their own idea of "now" is how they drift.
  const report = useRef(onCursor)
  report.current = onCursor
  useEffect(() => {
    report.current?.(index >= stops.length - 1 ? null : cursorNs)
  }, [cursorNs, index, stops.length])

  useEffect(() => {
    if (!playing) return
    const timer = window.setInterval(() => {
      setIndex((current) => {
        if (current >= stops.length - 1) {
          setPlaying(false)
          return current
        }
        return current + 1
      })
    }, STEP_MS)
    return () => window.clearInterval(timer)
  }, [playing, stops.length])

  const frame = useMemo(() => frameAt(waterfall, marks, cursorNs), [waterfall, marks, cursorNs])

  if (waterfall.rows.length === 0) return null

  return (
    <div className="replay">
      <div className="replay__controls">
        <button
          type="button"
          className="button"
          onClick={() => {
            if (index >= stops.length - 1) setIndex(0)
            setPlaying((was) => !was)
          }}
        >
          {playing ? t('replay.pause') : t('replay.play')}
        </button>
        <input
          className="replay__scrub"
          type="range"
          min={0}
          max={Math.max(0, stops.length - 1)}
          value={index}
          aria-label={t('replay.position')}
          onChange={(event) => {
            setPlaying(false)
            setIndex(Number(event.target.value))
          }}
        />
        <span className="replay__clock">
          {formatDurationNs(cursorNs)} / {formatDurationNs(waterfall.durationNs)}
        </span>
      </div>

      <div className="replay__track" aria-hidden="true">
        {marks.map((mark) => (
          <span
            key={mark.spanID}
            className={`replay__mark replay__mark--${mark.kind} ${
              mark.atNs <= cursorNs ? 'replay__mark--reached' : ''
            }`}
            style={{ left: `${percent(mark.atNs, waterfall.durationNs)}%` }}
            title={mark.label}
          />
        ))}
        <span className="replay__cursor" style={{ left: `${percent(cursorNs, waterfall.durationNs)}%` }} />
      </div>

      <div className="replay__panes">
        <section className="replay__pane">
          <h3 className="replay__title">{t('replay.running', { count: frame.running.length })}</h3>
          <ul className="replay__list">
            {frame.running.slice(0, 8).map((row) => (
              <li key={row.span.span_id}>
                <button type="button" className="replay__span" onClick={() => onSelect?.(row.span.span_id)}>
                  {row.span.service} · {row.span.operation}
                </button>
                <span className="replay__elapsed">{t('replay.soFar', { duration: formatDurationNs(cursorNs - row.startNs) })}</span>
              </li>
            ))}
            {frame.running.length === 0 && <li className="replay__quiet">{t('replay.running.none')}</li>}
          </ul>
        </section>

        <section className="replay__pane">
          <h3 className="replay__title">{t('replay.failed', { count: frame.marks.length })}</h3>
          <ul className="replay__list">
            {frame.marks.map((mark: ReplayMark) => (
              <li key={mark.spanID}>
                <button type="button" className="replay__span" onClick={() => onSelect?.(mark.spanID)}>
                  <span className={`replay__badge replay__badge--${mark.kind}`}>{mark.kind}</span>
                  {mark.label}
                </button>
                <span className="replay__elapsed">{t('replay.at', { time: formatDurationNs(mark.atNs) })}</span>
              </li>
            ))}
            {frame.marks.length === 0 && <li className="replay__quiet">{t('replay.failed.none')}</li>}
          </ul>
        </section>
      </div>
    </div>
  )
}

function percent(value: number, total: number): number {
  if (total <= 0) return 0
  return Math.min(100, Math.max(0, (value / total) * 100))
}
