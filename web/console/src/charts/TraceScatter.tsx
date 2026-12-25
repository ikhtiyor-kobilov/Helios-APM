import { useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { Link } from 'react-router'

import { formatClock, formatDurationNs } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import type { TraceSummary } from '../lib/api'
import './chart.css'

/*
 * Every trace in the list as a dot: when it started, how long it took, whether
 * it failed.
 *
 * A table sorted by duration answers "which was slowest" and nothing about
 * when; the slow ones bunched in the last five minutes and the slow ones
 * spread evenly across the hour are different problems, and only a picture
 * tells them apart. The duration axis is logarithmic because latency is: a
 * 20 ms request and a 4 s one on a linear axis put every ordinary request on
 * the floor.
 *
 * Each dot is a link to its trace, so the outlier somebody's eye lands on is
 * one click away. From the keyboard the dots are one tab stop, walked with the
 * arrows in time order (a roving tabindex): a hundred stops on 8px dots was a
 * hundred presses to get past the chart.
 */

const STEP: Record<string, number> = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }

const HEIGHT = 200
const PAD = { top: 12, right: 16, bottom: 24, left: 58 }

export function TraceScatter({ traces, from, to, search }: { traces: TraceSummary[]; from: string; to: string; search: string }) {
  const t = useT()
  const ref = useRef<SVGSVGElement | null>(null)
  const width = useWidth(ref)
  const [hover, setHover] = useState<TraceSummary | null>(null)
  const [current, setCurrent] = useState(0)
  const links = useRef(new Map<string, HTMLAnchorElement>())
  const keysId = useId()

  const start = Date.parse(from)
  const end = Date.parse(to)
  const { low, high, ticks } = useMemo(() => logScale(traces.map((trace) => trace.duration_ns)), [traces])
  // A trace that began before the window (the list is by end time) has no
  // place on its axis; it is still in the table below.
  const byTime = useMemo(
    () =>
      traces
        .filter((trace) => {
          const at = Date.parse(trace.start)
          return at >= start && at <= end
        })
        .sort((a, b) => Date.parse(a.start) - Date.parse(b.start)),
    [traces, start, end],
  )
  const focusable = byTime[Math.min(current, byTime.length - 1)]?.trace_id

  function walk(event: KeyboardEvent, index: number) {
    const next =
      event.key === 'Home' ? 0 : event.key === 'End' ? byTime.length - 1 : STEP[event.key] !== undefined ? index + STEP[event.key]! : -1
    if (next < 0 || next >= byTime.length) return
    event.preventDefault()
    setCurrent(next)
    links.current.get(byTime[next]!.trace_id)?.focus()
  }

  const plotW = width - PAD.left - PAD.right
  const plotH = HEIGHT - PAD.top - PAD.bottom
  const x = (at: number) => PAD.left + (end > start ? ((at - start) / (end - start)) * plotW : plotW / 2)
  const y = (ns: number) => {
    const value = Math.log10(Math.max(ns, low))
    return PAD.top + plotH - ((value - Math.log10(low)) / (Math.log10(high) - Math.log10(low))) * plotH
  }

  return (
    <div className="scatter">
      <span id={keysId} className="visually-hidden">
        {t('traces.scatter.keys')}
      </span>
      {/* A group, not an image: an image's children are not announced, and
          these are links. */}
      <svg
        ref={ref}
        className="scatter-svg"
        viewBox={`0 0 ${width} ${HEIGHT}`}
        style={{ height: HEIGHT }}
        role="group"
        aria-label={t('traces.scatter.label')}
        aria-describedby={keysId}
      >
        {ticks.map((tick) => (
          <g key={tick}>
            <line className="chart-grid" x1={PAD.left} x2={width - PAD.right} y1={y(tick)} y2={y(tick)} />
            <text className="chart-axis-label" x={PAD.left - 8} y={y(tick) + 3} textAnchor="end">
              {formatDurationNs(tick)}
            </text>
          </g>
        ))}
        <line className="chart-grid chart-grid-base" x1={PAD.left} x2={width - PAD.right} y1={PAD.top + plotH} y2={PAD.top + plotH} />
        {[0, 0.25, 0.5, 0.75, 1].map((fraction, i, all) => (
          <text
            key={fraction}
            className="chart-axis-label"
            x={PAD.left + fraction * plotW}
            y={HEIGHT - 6}
            textAnchor={i === 0 ? 'start' : i === all.length - 1 ? 'end' : 'middle'}
          >
            {formatClock(new Date(start + fraction * (end - start)).toISOString())}
          </text>
        ))}
        {/* Errors last, so a failed trace is never hidden under ten fine ones. */}
        {[...byTime]
          .sort((a, b) => Number(a.error_count > 0) - Number(b.error_count > 0))
          .map((trace) => (
            <Link
              key={trace.trace_id}
              ref={(node) => {
                if (node) links.current.set(trace.trace_id, node)
                else links.current.delete(trace.trace_id)
              }}
              to={{ pathname: `/traces/${trace.trace_id}`, search }}
              aria-label={t('traces.link', { id: trace.trace_id })}
              tabIndex={trace.trace_id === focusable ? 0 : -1}
              onKeyDown={(event) => walk(event, byTime.indexOf(trace))}
              onMouseEnter={() => setHover(trace)}
              onMouseLeave={() => setHover(null)}
              onFocus={() => {
                setHover(trace)
                setCurrent(byTime.indexOf(trace))
              }}
              onBlur={() => setHover(null)}
            >
              {/* The pointer's target, larger than the dot it draws. */}
              <circle className="scatter-hit" cx={x(Date.parse(trace.start))} cy={y(trace.duration_ns)} r={10} />
              <circle
                className={trace.error_count > 0 ? 'scatter-dot scatter-dot-error' : 'scatter-dot'}
                cx={x(Date.parse(trace.start))}
                cy={y(trace.duration_ns)}
                r={hover?.trace_id === trace.trace_id ? 6 : 4}
              />
            </Link>
          ))}
      </svg>
      {hover && (
        <div
          className="chart-tooltip scatter-tooltip"
          style={{
            left: `${(x(Date.parse(hover.start)) / width) * 100}%`,
            top: `${y(hover.duration_ns) + 10}px`,
            transform: x(Date.parse(hover.start)) > width / 2 ? 'translate(calc(-100% - 10px), 0)' : 'translate(10px, 0)',
          }}
        >
          <div className="chart-tooltip-time">{formatClock(hover.start)}</div>
          <div className="scatter-tooltip-op">
            <strong>{hover.root_service || t('traces.rootHidden')}</strong> {hover.root_operation}
          </div>
          <div className="chart-tooltip-row">
            <i className="chart-swatch" style={{ background: hover.error_count > 0 ? 'var(--error)' : 'var(--secondary-500)' }} />
            <span>{t('traces.column.duration')}</span>
            <span className="num">{formatDurationNs(hover.duration_ns)}</span>
          </div>
          {hover.error_count > 0 && (
            <div className="chart-tooltip-row">
              <i className="chart-swatch" style={{ background: 'var(--error)' }} />
              <span>{t('traces.column.errors')}</span>
              <span className="num">{hover.error_count}</span>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** Decade bounds around the durations, with a tick at each decade and at the
 *  1-2-5 steps between when there are few decades to fill. */
export function logScale(durations: number[]): { low: number; high: number; ticks: number[] } {
  const positive = durations.filter((d) => d > 0 && Number.isFinite(d))
  const min = positive.length ? Math.min(...positive) : 1e6
  const max = positive.length ? Math.max(...positive) : 1e9
  let low = 10 ** Math.floor(Math.log10(min))
  let high = 10 ** Math.ceil(Math.log10(max))
  if (high <= low) high = low * 10
  // At least two decades, or the dots squash into a band.
  if (high / low < 100) low = high / 100
  const decades = Math.round(Math.log10(high / low))
  const ticks: number[] = []
  for (let decade = low; decade <= high * 1.0001; decade *= 10) {
    ticks.push(decade)
    if (decades <= 2 && decade < high) ticks.push(decade * 2, decade * 5)
  }
  return { low, high, ticks: ticks.filter((tick) => tick <= high * 1.0001) }
}

function useWidth(ref: React.RefObject<SVGSVGElement | null>): number {
  const [width, setWidth] = useState(720)
  useLayoutEffect(() => {
    const svg = ref.current
    if (!svg || typeof ResizeObserver === 'undefined') return
    const measure = (next: number) => {
      if (next > PAD.left + PAD.right) setWidth(Math.round(next))
    }
    measure(svg.getBoundingClientRect().width)
    const observer = new ResizeObserver(([entry]) => entry && measure(entry.contentRect.width))
    observer.observe(svg)
    return () => observer.disconnect()
  }, [ref])
  return width
}
