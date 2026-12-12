import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'

import { formatClock, formatDay } from '../lib/format'
import { useOptionalQueryState } from '../state/query'
import { bucketAt, clearCursor, setCursor, useCursor } from './cursor'
import type { Geometry, Series } from './scale'
import {
  areaPath,
  bandPath,
  indexAtFraction,
  linePath,
  maxOf,
  niceCeiling,
  readableTicks,
  xAt,
  xAtTime,
  yAt,
} from './scale'
import './chart.css'
import { useT } from '../i18n/I18nProvider'
import { CopyButton } from '../ui/CopyButton'

/*
 * One measure over time.
 *
 * Deliberately one y axis. A chart with throughput on the left and latency on
 * the right invites the reader to see a relationship in what is really two
 * arbitrary scalings, so pages stack separate charts instead — they share an
 * x axis, and comparing them is honest.
 *
 * Three things a reader does with a chart in a console, and all three are
 * here:
 *
 *   hover   — "what was the value at 14:32": a cursor and a tooltip;
 *   click   — "show me the requests behind that spike": `onPick` hands the
 *             bucket under the pointer to the page, which opens them;
 *   drag    — "zoom into that": the stretch dragged across becomes the
 *             console's window, so every other chart and table on the page
 *             follows it. Back undoes it.
 */

export interface ChartSeries {
  id: string
  label: string
  values: Series
  /** CSS colour for the mark. Text stays in the ink tokens; the swatch beside
   *  it carries the identity. */
  color: string
  /** `bar` series are stacked, in the order given, bottom first. */
  kind?: 'line' | 'area' | 'bar'
  /** Soft is the thin edge of a band, strong the line being read. */
  weight?: 'strong' | 'soft'
  /** Dashed: a comparison — the same window yesterday, the baseline. */
  dashed?: boolean
}

export interface ChartBand {
  label: string
  lower: Series
  upper: Series
  color: string
}

/*
 * A marker on the time axis: a deploy, a maintenance, the moment an incident
 * started. The chart draws them and knows nothing else about them.
 */
export interface ChartMarker {
  id: string
  at: string
  /** Set for a window — a maintenance, a load test — which is drawn as a band
   *  rather than a line, because how long it covered is the point. */
  until?: string
  label: string
}

export interface ChartReference {
  value: number
  label: string
}

/** One bucket of the chart, as the page is handed it on a click. */
export interface ChartPick {
  index: number
  from: string
  to: string
}

export interface TimeSeriesChartProps {
  timestamps: readonly string[]
  series: ChartSeries[]
  band?: ChartBand
  /** Renders a value for the axis, the tooltip and the accessible table. */
  format: (value: number) => string
  reference?: ChartReference
  markers?: ChartMarker[]
  height?: number
  /** What the chart shows, for a reader who cannot see it. */
  label: string
  /** A click on a bucket. Without it a click does nothing. */
  onPick?: (pick: ChartPick) => void
  /** The bucket the page has picked, highlighted until it is cleared. */
  picked?: number | null
  /** The reading beside each legend name when nothing is hovered: the newest
   *  bucket's (a rate, a latency: "what is it now"), or the window's total (a
   *  count of lines or requests, whose newest bucket is usually empty). */
  legend?: 'latest' | 'total'
  /** A drag across the plot. Defaults to the console's window; `false` turns
   *  zooming off (a chart of something other than the window). */
  onRange?: ((from: string, to: string) => void) | false
  /** Buckets of the first series that left their usual range, each ringed.
   *  The shape carries it as well as the colour, and the page names them in
   *  words beside the chart. */
  outliers?: readonly number[]
}

/* The width drawn before the plot has been measured, and wherever it cannot be
   (jsdom has no layout). */
const VIEW_WIDTH = 720
const PADDING = { top: 10, right: 14, bottom: 20, left: 52 }
/* Below this many pixels a drag is a click that wobbled. */
const DRAG_THRESHOLD = 6

export function TimeSeriesChart({
  timestamps,
  series,
  band,
  format,
  reference,
  markers,
  height = 168,
  label,
  onPick,
  picked,
  onRange,
  legend = 'latest',
  outliers,
}: TimeSeriesChartProps) {
  const t = useT()
  const query = useOptionalQueryState()
  const [showTable, setShowTable] = useState(false)
  const zoom = onRange === false ? null : (onRange ?? query?.setAbsolute ?? null)

  const gradient = useId()
  const [hover, setHover] = useState<number | null>(null)
  const [drag, setDrag] = useState<{ start: number; end: number } | null>(null)
  const plotRef = useRef<SVGSVGElement | null>(null)
  const width = usePlotWidth(plotRef)

  const geometry: Geometry = useMemo(() => ({ width, height, ...PADDING }), [width, height])
  const count = timestamps.length

  // Share the hovered moment with the other charts on the page, and echo theirs.
  useEffect(() => {
    const at = hover === null ? NaN : Date.parse(timestamps[hover] ?? '')
    if (Number.isNaN(at)) clearCursor(gradient)
    else setCursor(at, gradient)
  }, [hover, timestamps, gradient])
  useEffect(() => () => clearCursor(gradient), [gradient])
  const cursor = useCursor()
  const shown = hover ?? (cursor && cursor.owner !== gradient ? bucketAt(timestamps, cursor.at) : null)

  const bars = useMemo(() => series.filter((s) => s.kind === 'bar'), [series])
  const lines = useMemo(() => series.filter((s) => s.kind !== 'bar'), [series])

  /* With bars on the chart every point sits in the middle of its slot, so a
     line drawn over the bars passes through their centres rather than their
     left edges. Moving the plot's edges in by half a slot does exactly that
     with the same xAt. */
  const slot = count > 0 ? (width - PADDING.left - PADDING.right) / count : 0
  const lineGeometry: Geometry = useMemo(
    () =>
      bars.length > 0
        ? { ...geometry, left: geometry.left + slot / 2, right: geometry.right + slot / 2 }
        : geometry,
    [bars.length, geometry, slot],
  )

  const stacked = useMemo(() => {
    const tops: number[] = new Array(count).fill(0)
    return bars.map((bar) =>
      bar.values.map((value, index) => {
        const base = tops[index] ?? 0
        const top = base + (value ?? 0)
        tops[index] = top
        return { base, top }
      }),
    )
  }, [bars, count])

  const max = useMemo(() => {
    const fromLines = maxOf(...lines.map((s) => s.values))
    const fromBars = stacked.length
      ? Math.max(0, ...stacked[stacked.length - 1]!.map((cell) => cell.top))
      : 0
    const fromBand = band ? maxOf(band.upper) : 0
    // The reference line is part of the picture: a 1% threshold on a chart
    // that peaks at 0.2% must still be visible, or the rule is a claim the
    // chart quietly hides.
    return niceCeiling(Math.max(fromLines, fromBars, fromBand, reference?.value ?? 0))
  }, [lines, stacked, band, reference])

  const ticks = useMemo(() => readableTicks(max, format), [max, format])

  const indexAt = useCallback(
    (clientX: number): number | null => {
      const svg = plotRef.current
      if (!svg || count === 0) return null
      const box = svg.getBoundingClientRect()
      const scale = box.width / width
      if (bars.length > 0) {
        const left = box.left + PADDING.left * scale
        const inner = (width - PADDING.left - PADDING.right) * scale
        const fraction = (clientX - left) / inner
        return Math.min(count - 1, Math.max(0, Math.floor(fraction * count)))
      }
      const left = box.left + PADDING.left * scale
      const inner = (width - PADDING.left - PADDING.right) * scale
      return indexAtFraction((clientX - left) / inner, count)
    },
    [count, width, bars.length],
  )

  const pointerX = (clientX: number) => {
    const svg = plotRef.current
    if (!svg) return 0
    const box = svg.getBoundingClientRect()
    return (clientX - box.left) * (width / box.width)
  }

  const bucketBounds = useCallback(
    (index: number): { from: string; to: string } => {
      const from = timestamps[index]!
      const next = timestamps[index + 1]
      if (next) return { from, to: next }
      const previous = timestamps[index - 1]
      const step = previous ? Date.parse(from) - Date.parse(previous) : 60_000
      return { from, to: new Date(Date.parse(from) + step).toISOString() }
    },
    [timestamps],
  )

  const onPointerDown = (event: React.PointerEvent<SVGSVGElement>) => {
    if (event.button !== 0 || count === 0) return
    const x = pointerX(event.clientX)
    setDrag({ start: x, end: x })
    event.currentTarget.setPointerCapture?.(event.pointerId)
  }

  const onPointerMove = (event: React.PointerEvent<SVGSVGElement>) => {
    setHover(indexAt(event.clientX))
    if (drag) setDrag({ ...drag, end: pointerX(event.clientX) })
  }

  const onPointerUp = (event: React.PointerEvent<SVGSVGElement>) => {
    const current = drag
    setDrag(null)
    if (!current) return
    const moved = Math.abs(current.end - current.start)
    if (moved >= DRAG_THRESHOLD && zoom && count > 1) {
      const svg = plotRef.current!
      const box = svg.getBoundingClientRect()
      const toClient = (x: number) => box.left + x * (box.width / width)
      const a = indexAt(toClient(Math.min(current.start, current.end)))
      const b = indexAt(toClient(Math.max(current.start, current.end)))
      if (a !== null && b !== null) {
        const from = bucketBounds(a).from
        const to = bucketBounds(b).to
        if (Date.parse(to) - Date.parse(from) >= 60_000) zoom(from, to)
      }
      return
    }
    if (onPick) {
      const index = indexAt(event.clientX)
      if (index !== null) onPick({ index, ...bucketBounds(index) })
    }
  }

  const onKey = useCallback(
    (event: React.KeyboardEvent<SVGSVGElement>) => {
      if (count === 0) return
      if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
        event.preventDefault()
        const step = event.key === 'ArrowRight' ? 1 : -1
        setHover((current) => {
          const next = (current ?? (step > 0 ? -1 : count)) + step
          return Math.min(count - 1, Math.max(0, next))
        })
      } else if (event.key === 'Enter' && onPick && hover !== null) {
        onPick({ index: hover, ...bucketBounds(hover) })
      } else if (event.key === 'Escape') {
        setHover(null)
      }
    },
    [count, onPick, hover, bucketBounds],
  )

  // Markers are placed by their own clock, not by bucket index: a deploy did
  // not happen on a bucket boundary.
  const placedMarkers = useMemo(() => {
    if (!markers?.length || count === 0) return []
    const from = Date.parse(timestamps[0] ?? '')
    const to = Date.parse(timestamps[count - 1] ?? '')
    return markers
      .map((marker) => {
        const x = xAtTime(Date.parse(marker.at), from, to, lineGeometry)
        if (x === null) return null
        const endX = marker.until ? xAtTime(Date.parse(marker.until), from, to, lineGeometry) : null
        return { marker, x, endX }
      })
      .filter((placed): placed is { marker: ChartMarker; x: number; endX: number | null } => placed !== null)
  }, [markers, timestamps, count, lineGeometry])

  const hoverX = shown === null ? 0 : xAt(shown, count, lineGeometry)
  const legendItems = band ? [{ id: band.label, label: band.label, color: band.color }, ...series] : series
  const plotBottom = height - PADDING.bottom
  const barWidth = Math.max(1, slot - Math.min(4, slot * 0.25))

  return (
    <div className="chart">
      <div className="chart-plot">
        <svg
          ref={plotRef}
          className={onPick ? 'chart-svg chart-svg-pickable' : 'chart-svg'}
          viewBox={`0 0 ${width} ${height}`}
          style={{ height }}
          role="img"
          aria-label={label}
          tabIndex={0}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerLeave={() => setHover(null)}
          onKeyDown={onKey}
        >
          <defs>
            {lines
              .filter((line) => line.kind === 'area')
              .map((line) => (
                <linearGradient key={line.id} id={`${gradient}-${line.id}`} x1="0" x2="0" y1="0" y2="1">
                  <stop offset="0%" stopColor={line.color} stopOpacity="0.32" />
                  <stop offset="100%" stopColor={line.color} stopOpacity="0.02" />
                </linearGradient>
              ))}
          </defs>
          {ticks.map((tick) => {
            const y = yAt(tick, max, geometry)
            return (
              <g key={tick}>
                <line className={tick === 0 ? 'chart-grid chart-grid-base' : 'chart-grid'} x1={PADDING.left} x2={width - PADDING.right} y1={y} y2={y} />
                <text className="chart-axis-label" x={PADDING.left - 8} y={y + 3} textAnchor="end">
                  {format(tick)}
                </text>
              </g>
            )
          })}

          {placedMarkers.map(({ marker, x, endX }) => (
            <g key={marker.id} className="chart-marker">
              {endX !== null && endX > x && (
                <rect
                  className="chart-marker-band"
                  x={x}
                  y={PADDING.top}
                  width={endX - x}
                  height={plotBottom - PADDING.top}
                />
              )}
              <line className="chart-marker-line" x1={x} x2={x} y1={PADDING.top} y2={plotBottom} />
              {/* A native title: the marker is a hairline, and a hover layer of
                  its own would fight the one that reads values off the chart. */}
              <title>{marker.label}</title>
            </g>
          ))}

          {picked !== null && picked !== undefined && picked < count && (
            <rect
              className="chart-picked"
              x={bars.length > 0 ? PADDING.left + picked * slot : xAt(picked, count, lineGeometry) - Math.max(6, slot) / 2}
              y={PADDING.top}
              width={bars.length > 0 ? slot : Math.max(6, slot)}
              height={plotBottom - PADDING.top}
            />
          )}

          {stacked.map((cells, s) => (
            <g key={bars[s]!.id} fill={bars[s]!.color} className="chart-bars">
              {cells.map((cell, index) =>
                cell.top > cell.base ? (
                  <rect
                    key={index}
                    x={PADDING.left + index * slot + (slot - barWidth) / 2}
                    y={yAt(cell.top, max, geometry)}
                    width={barWidth}
                    height={Math.max(1, yAt(cell.base, max, geometry) - yAt(cell.top, max, geometry))}
                    opacity={shown === null || shown === index ? 1 : 0.55}
                  />
                ) : null,
              )}
            </g>
          ))}

          {band && (
            <path className="chart-band" d={bandPath(band.lower, band.upper, max, lineGeometry)} fill={band.color} />
          )}

          {lines.map((line) => {
            const className = [
              'chart-line',
              line.weight === 'soft' ? 'chart-line-soft' : '',
              line.dashed ? 'chart-line-dashed' : '',
            ]
              .filter(Boolean)
              .join(' ')
            return line.kind === 'area' ? (
              <g key={line.id}>
                <path className="chart-area" d={areaPath(line.values, max, lineGeometry)} fill={`url(#${gradient}-${line.id})`} />
                <path className={className} d={linePath(line.values, max, lineGeometry)} stroke={line.color} />
              </g>
            ) : (
              <path key={line.id} className={className} d={linePath(line.values, max, lineGeometry)} stroke={line.color} />
            )
          })}

          {outliers &&
            lines[0] &&
            outliers.map((index) => {
              const value = lines[0]!.values[index]
              if (value === null || value === undefined) return null
              return (
                <circle
                  key={`outlier-${index}`}
                  className="chart-outlier"
                  cx={xAt(index, count, lineGeometry)}
                  cy={yAt(value, max, lineGeometry)}
                  r={5}
                />
              )
            })}

          {/* Where each line ends, so "what is it now" is answered without a
              hover: the newest reading is the one most often wanted. */}
          {shown === null &&
            lines.map((line) => {
              const last = lastIndex(line.values)
              if (last < 0 || line.dashed || line.weight === 'soft') return null
              return (
                <circle
                  key={line.id}
                  className="chart-end"
                  cx={xAt(last, count, lineGeometry)}
                  cy={yAt(line.values[last]!, max, lineGeometry)}
                  r={3}
                  fill={line.color}
                />
              )
            })}

          {reference && reference.value <= max && (
            <g>
              <line
                className="chart-reference"
                x1={PADDING.left}
                x2={width - PADDING.right}
                y1={yAt(reference.value, max, geometry)}
                y2={yAt(reference.value, max, geometry)}
              />
              <text
                className="chart-reference-label"
                x={width - PADDING.right}
                y={yAt(reference.value, max, geometry) - 5}
                textAnchor="end"
              >
                {reference.label}
              </text>
            </g>
          )}

          {shown !== null && (
            <g className="chart-cursor">
              <line x1={hoverX} x2={hoverX} y1={PADDING.top} y2={plotBottom} />
              {lines.map((line) => {
                const value = line.values[shown]
                if (value === null || value === undefined) return null
                return <circle key={line.id} cx={hoverX} cy={yAt(value, max, lineGeometry)} r={3.5} fill={line.color} />
              })}
            </g>
          )}

          {drag && Math.abs(drag.end - drag.start) >= DRAG_THRESHOLD && (
            <rect
              className="chart-brush"
              x={Math.max(PADDING.left, Math.min(drag.start, drag.end))}
              y={PADDING.top}
              width={Math.abs(drag.end - drag.start)}
              height={plotBottom - PADDING.top}
            />
          )}

          {count > 1 && <TimeAxis timestamps={timestamps} geometry={lineGeometry} height={height} />}
        </svg>

        {hover !== null && timestamps[hover] && !drag && (
          <div
            className="chart-tooltip"
            style={{
              left: `${(hoverX / width) * 100}%`,
              transform: hover > count / 2 ? 'translate(calc(-100% - 10px), 0)' : 'translate(10px, 0)',
            }}
          >
            <div className="chart-tooltip-time">{formatClock(timestamps[hover]!)}</div>
            {band && (
              <div className="chart-tooltip-row">
                <i className="chart-swatch" style={{ background: band.color }} />
                <span>{band.label}</span>
                <span className="num">
                  {format(band.lower[hover] ?? 0)} – {format(band.upper[hover] ?? 0)}
                </span>
              </div>
            )}
            {[...series].reverse().map((line) => (
              <div className="chart-tooltip-row" key={line.id}>
                <i className="chart-swatch" style={{ background: line.color }} />
                <span>{line.label}</span>
                <span className="num">
                  {line.values[hover] === null || line.values[hover] === undefined ? '—' : format(line.values[hover]!)}
                </span>
              </div>
            ))}
            {onPick && <div className="chart-tooltip-hint">{t('chart.clickHint')}</div>}
          </div>
        )}
      </div>

      {legendItems.length > 1 && (
        <ul className="chart-legend">
          {legendItems.map((item) => {
            // The reading beside each name: the hovered bucket's, else the
            // newest one or the window's total. A legend that only names
            // colours sends the eye back and forth between it and the plot.
            const values = 'values' in item ? item.values : null
            let value: number | null | undefined = null
            if (values && shown !== null) value = values[shown]
            else if (values && legend === 'total') value = sumOf(values)
            else if (values) {
              const at = lastIndex(values)
              value = at >= 0 ? values[at] : null
            }
            return (
              <li key={item.id} className={'dashed' in item && item.dashed ? 'is-dashed' : undefined}>
                <i className="chart-swatch" style={{ background: item.color }} />
                <span className="chart-legend-label">{item.label}</span>
                {value !== null && value !== undefined && <span className="chart-legend-value num">{format(value)}</span>}
              </li>
            )
          })}
        </ul>
      )}

      {/* The same numbers as a table, for a screen reader and for anyone who
          needs the value rather than the shape. Hidden by a box around it: a
          table does not shrink to the 1px .sr-only gives it, and an absolutely
          placed one taller than the page leaves a blank stretch to scroll
          through below the content. The toggle shows it to sighted readers
          too: during an incident the exact number at 14:32 is what gets pasted
          into the ticket, and reading it off a hover tooltip is a squint. */}
      <div className="chart-tools">
        <button type="button" className="button chart-table-toggle" aria-pressed={showTable} onClick={() => setShowTable((on) => !on)}>
          {t('chart.table')}
        </button>
        {showTable && <CopyButton text={chartCsv(timestamps, series)} label={t('chart.copyCsv')} />}
      </div>
      <div className={showTable ? 'chart-table' : 'sr-only'}>
        <table>
          <caption>{label}</caption>
          <thead>
            <tr>
              <th scope="col">{t('chart.time')}</th>
              {series.map((line) => (
                <th scope="col" key={line.id}>
                  {line.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {timestamps.map((timestamp, index) => (
              <tr key={timestamp}>
                <th scope="row">{formatClock(timestamp)}</th>
                {series.map((line) => (
                  <td key={line.id}>
                    {line.values[index] === null || line.values[index] === undefined
                      ? t('chart.noData')
                      : format(line.values[index]!)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

/** The chart's numbers as CSV: ISO time, then one raw value per series, empty
 *  where nothing was measured. Raw rather than formatted, so a spreadsheet can
 *  sum it. */
export function chartCsv(timestamps: readonly string[], series: ChartSeries[]): string {
  const cell = (text: string) => (/[",\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text)
  const head = ['time', ...series.map((line) => cell(line.label))].join(',')
  const rows = timestamps.map((timestamp, index) =>
    [timestamp, ...series.map((line) => {
      const value = line.values[index]
      return value === null || value === undefined || !Number.isFinite(value) ? '' : String(value)
    })].join(','),
  )
  return [head, ...rows].join('\n')
}

/** The newest bucket with a measurement, or -1. */
function lastIndex(values: Series): number {
  for (let i = values.length - 1; i >= 0; i -= 1) {
    const value = values[i]
    if (value !== null && value !== undefined && Number.isFinite(value)) return i
  }
  return -1
}

/** The sum of a series' readings, or null when it has none: a total of nothing
 *  measured is not zero. */
function sumOf(values: Series): number | null {
  let sum: number | null = null
  for (const value of values) {
    if (value !== null && value !== undefined && Number.isFinite(value)) sum = (sum ?? 0) + value
  }
  return sum
}

/** Up to five evenly spaced times under the plot. The two ends alone left a
 *  reader counting buckets to find 14:30 on a six-hour chart. A window longer
 *  than a day gets the date too. */
function TimeAxis({ timestamps, geometry, height }: { timestamps: readonly string[]; geometry: Geometry; height: number }) {
  const count = timestamps.length
  const span = Date.parse(timestamps[count - 1]!) - Date.parse(timestamps[0]!)
  const plot = geometry.width - geometry.left - geometry.right
  const labels = Math.max(2, Math.min(5, Math.floor(plot / 110)))
  const picks = new Set<number>()
  for (let i = 0; i < labels; i++) picks.add(Math.round((i / (labels - 1)) * (count - 1)))
  const long = span > 20 * 3600 * 1000

  return (
    <>
      {[...picks].map((index, position) => {
        const at = new Date(timestamps[index]!)
        const text = long
          ? `${formatDay(at)} ${at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false })}`
          : at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false })
        const anchor = position === 0 ? 'start' : position === picks.size - 1 ? 'end' : 'middle'
        return (
          <text key={index} className="chart-axis-label" x={xAt(index, count, geometry)} y={height - 6} textAnchor={anchor}>
            {text}
          </text>
        )
      })}
    </>
  )
}

/** The plot's own width in pixels, so the viewBox is drawn one unit to a pixel.
 *  A fixed viewBox in a box of any other shape is letterboxed — a wide panel
 *  had the chart floating in its middle — or scaled down, which took the axis
 *  labels to seven pixels in a half-width panel. */
function usePlotWidth(ref: React.RefObject<SVGSVGElement | null>): number {
  const [width, setWidth] = useState(VIEW_WIDTH)
  useLayoutEffect(() => {
    const svg = ref.current
    if (!svg || typeof ResizeObserver === 'undefined') return
    const measure = (next: number) => {
      // Below the axis padding there is no plot to draw; keep the last width.
      if (next > PADDING.left + PADDING.right) setWidth(Math.round(next))
    }
    measure(svg.getBoundingClientRect().width)
    const observer = new ResizeObserver(([entry]) => entry && measure(entry.contentRect.width))
    observer.observe(svg)
    return () => observer.disconnect()
  }, [ref])
  return width
}
