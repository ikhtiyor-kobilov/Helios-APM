/*
 * A chart small enough to sit inside a row.
 *
 * Not TimeSeriesChart with its furniture removed: that one exists to be
 * *read* — axes, ticks, a hover that answers "what was it at 14:32". This one
 * exists to be *glanced at*, and answers only "was this flat, or did it move".
 * Anyone who needs the first question answered follows the link to the service
 * page, which is why this stays free of interaction.
 */

interface Props {
  values: number[]
  /** Named for a screen reader, which is handed the shape's meaning rather
   *  than a path of coordinates it cannot say anything useful about. */
  label: string
  color: string
  width?: number
  height?: number
}

export function Sparkline({ values, label, color, width = 132, height = 28 }: Props) {
  if (values.length < 2) return null

  const top = Math.max(...values)
  const bottom = Math.min(...values)
  // A constant series is the quiet case, not the edge case: a service at a
  // steady rate all window would otherwise divide by a zero range.
  const span = top - bottom || 1
  const pad = 2
  const usable = height - pad * 2

  const x = (i: number) => (i / (values.length - 1)) * width
  const y = (v: number) => pad + usable - ((v - bottom) / span) * usable

  const line = values.map((v, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`).join(' ')
  const area = `${line} L${width} ${height} L0 ${height} Z`

  return (
    <svg
      className="sparkline"
      viewBox={`0 0 ${width} ${height}`}
      width={width}
      height={height}
      preserveAspectRatio="none"
      role="img"
      aria-label={label}
    >
      <path d={area} fill={color} opacity="0.14" />
      <path d={line} data-line="" fill="none" stroke={color} strokeWidth="1.5"
        strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
