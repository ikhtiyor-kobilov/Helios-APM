import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'

import { formatClock } from '../lib/format'
import type { Geometry, Series } from './scale'
import {
  areaPath,
  bandPath,
  indexAtFraction,
  linePath,
  maxOf,
  niceCeiling,
  ticksTo,
  xAt,
  xAtTime,
  yAt,
} from './scale'
import './chart.css'
import { useT } from '../i18n/I18nProvider'

/*
 * One measure over time.
 *
 * Deliberately one y axis. A chart with throughput on the left and latency on
 * the right invites the reader to see a relationship in what is really two
 * arbitrary scalings, so the service page stacks separate charts instead —
 * they share an x axis, and comparing them is honest.
 *
 * The hover layer is not an extra: a chart in a console is asked "what was the
 * value at 14:32", and a picture that cannot answer that sends the operator to
 * a query console instead.
 */

export interface ChartSeries {
  id: string
  label: string
  values: Series
  /** CSS colour for the mark. Text stays in the ink tokens; the swatch beside
   *  it carries the identity. */
  color: string
  kind?: 'line' | 'area'
  /** Soft is the thin edge of a band, strong the line being read. */
  weight?: 'strong' | 'soft'
}

export interface ChartBand {
  label: string
  lower: Series
  upper: Series
  color: string
}

/*
 * A marker on the time axis: a deploy, a maintenance, the moment an incident
 * started.
 *
 * The chart draws them and knows nothing else about them. Which markers to
 * show — annotations, change events, or both — is the page's decision, and
 * putting that decision here would make the chart a second place that has to
 * agree with the console about what a deploy is.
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
}

/* The width drawn before the plot has been measured, and wherever it cannot be
   (jsdom has no layout). */
const VIEW_WIDTH = 720
const PADDING = { top: 10, right: 14, bottom: 20, left: 52 }

export function TimeSeriesChart({
  timestamps,
  series,
  band,
  format,
  reference,
  markers,
  height = 168,
  label,
}: TimeSeriesChartProps) {
  const t = useT()
  const [hover, setHover] = useState<number | null>(null)
  const plotRef = useRef<SVGSVGElement | null>(null)
  const width = usePlotWidth(plotRef)

  const geometry: Geometry = { width, height, ...PADDING }

  const max = useMemo(() => {
    const fromSeries = maxOf(...series.map((s) => s.values))
    const fromBand = band ? maxOf(band.upper) : 0
    // The reference line is part of the picture: a 1% threshold on a chart
    // that peaks at 0.2% must still be visible, or the rule is a claim the
    // chart quietly hides.
    return niceCeiling(Math.max(fromSeries, fromBand, reference?.value ?? 0))
  }, [series, band, reference])

  const count = timestamps.length
  const ticks = useMemo(() => ticksTo(max, 4), [max])

  const onPointer = useCallback(
    (event: React.PointerEvent<SVGSVGElement>) => {
      const svg = plotRef.current
      if (!svg || count === 0) return
      const box = svg.getBoundingClientRect()
      // The plot is inset by the axis padding, in viewBox units; convert once
      // rather than trying to read pixel positions off a scaled SVG.
      const scale = box.width / width
      const left = box.left + PADDING.left * scale
      const inner = (width - PADDING.left - PADDING.right) * scale
      setHover(indexAtFraction((event.clientX - left) / inner, count))
    },
    [count, width],
  )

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
      } else if (event.key === 'Escape') {
        setHover(null)
      }
    },
    [count],
  )

  // Markers are placed by their own clock, not by bucket index: a deploy did
  // not happen on a bucket boundary.
  const placedMarkers = useMemo(() => {
    if (!markers?.length || count === 0) return []
    const from = Date.parse(timestamps[0] ?? '')
    const to = Date.parse(timestamps[count - 1] ?? '')
    return markers
      .map((marker) => {
        const x = xAtTime(Date.parse(marker.at), from, to, geometry)
        if (x === null) return null
        const endX = marker.until ? xAtTime(Date.parse(marker.until), from, to, geometry) : null
        return { marker, x, endX }
      })
      .filter((placed): placed is { marker: ChartMarker; x: number; endX: number | null } => placed !== null)
  }, [markers, timestamps, count, geometry])

  const hoverX = hover === null ? 0 : xAt(hover, count, geometry)
  const legendItems = band ? [{ id: band.label, label: band.label, color: band.color }, ...series] : series

  return (
    <div className="chart">
      <div className="chart-plot">
        <svg
          ref={plotRef}
          className="chart-svg"
          viewBox={`0 0 ${width} ${height}`}
          style={{ height }}
          role="img"
          aria-label={label}
          tabIndex={0}
          onPointerMove={onPointer}
          onPointerLeave={() => setHover(null)}
          onKeyDown={onKey}
        >
          {ticks.map((tick) => {
            const y = yAt(tick, max, geometry)
            return (
              <g key={tick}>
                <line
                  className="chart-grid"
                  x1={PADDING.left}
                  x2={width - PADDING.right}
                  y1={y}
                  y2={y}
                />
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
                  height={height - PADDING.top - PADDING.bottom}
                />
              )}
              <line
                className="chart-marker-line"
                x1={x}
                x2={x}
                y1={PADDING.top}
                y2={height - PADDING.bottom}
              />
              {/* A native title: the marker is a hairline, and a hover layer of
                  its own would fight the one that reads values off the chart. */}
              <title>{marker.label}</title>
            </g>
          ))}

          {band && (
            <path
              className="chart-band"
              d={bandPath(band.lower, band.upper, max, geometry)}
              fill={band.color}
            />
          )}

          {series.map((line) =>
            line.kind === 'area' ? (
              <g key={line.id}>
                <path className="chart-area" d={areaPath(line.values, max, geometry)} fill={line.color} />
                <path
                  className="chart-line"
                  d={linePath(line.values, max, geometry)}
                  stroke={line.color}
                />
              </g>
            ) : (
              <path
                key={line.id}
                className={line.weight === 'soft' ? 'chart-line chart-line-soft' : 'chart-line'}
                d={linePath(line.values, max, geometry)}
                stroke={line.color}
              />
            ),
          )}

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

          {hover !== null && (
            <g className="chart-cursor">
              <line x1={hoverX} x2={hoverX} y1={PADDING.top} y2={height - PADDING.bottom} />
              {series.map((line) => {
                const value = line.values[hover]
                if (value === null || value === undefined) return null
                return (
                  <circle
                    key={line.id}
                    cx={hoverX}
                    cy={yAt(value, max, geometry)}
                    r={3.5}
                    fill={line.color}
                  />
                )
              })}
            </g>
          )}

          {count > 1 && (
            <>
              <text className="chart-axis-label" x={PADDING.left} y={height - 6}>
                {formatClock(timestamps[0]!)}
              </text>
              <text
                className="chart-axis-label"
                x={width - PADDING.right}
                y={height - 6}
                textAnchor="end"
              >
                {formatClock(timestamps[count - 1]!)}
              </text>
            </>
          )}
        </svg>

        {hover !== null && timestamps[hover] && (
          <div
            className="chart-tooltip"
            style={{
              left: `${(hover / Math.max(1, count - 1)) * 100}%`,
              transform: hover > count / 2 ? 'translate(-100%, 0)' : 'none',
            }}
          >
            <div className="chart-tooltip-time">{formatClock(timestamps[hover]!)}</div>
            {placedMarkers.map(({ marker, x, endX }) => (
            <g key={marker.id} className="chart-marker">
              {endX !== null && endX > x && (
                <rect
                  className="chart-marker-band"
                  x={x}
                  y={PADDING.top}
                  width={endX - x}
                  height={height - PADDING.top - PADDING.bottom}
                />
              )}
              <line
                className="chart-marker-line"
                x1={x}
                x2={x}
                y1={PADDING.top}
                y2={height - PADDING.bottom}
              />
              {/* A native title: the marker is a hairline, and a hover layer of
                  its own would fight the one that reads values off the chart. */}
              <title>{marker.label}</title>
            </g>
          ))}

          {band && (
              <div className="chart-tooltip-row">
                <i className="chart-swatch" style={{ background: band.color }} />
                <span>{band.label}</span>
                <span className="num">
                  {format(band.lower[hover] ?? 0)} – {format(band.upper[hover] ?? 0)}
                </span>
              </div>
            )}
            {series.map((line) => (
              <div className="chart-tooltip-row" key={line.id}>
                <i className="chart-swatch" style={{ background: line.color }} />
                <span>{line.label}</span>
                <span className="num">
                  {line.values[hover] === null || line.values[hover] === undefined
                    ? '—'
                    : format(line.values[hover]!)}
                </span>
              </div>
            ))}
          </div>
        )}
      </div>

      {legendItems.length > 1 && (
        <ul className="chart-legend">
          {legendItems.map((item) => (
            <li key={item.id}>
              <i className="chart-swatch" style={{ background: item.color }} />
              {item.label}
            </li>
          ))}
        </ul>
      )}

      {/* The same numbers as a table, for a screen reader and for anyone who
          needs the value rather than the shape. */}
      <table className="sr-only">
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
