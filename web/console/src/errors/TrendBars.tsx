/*
 * Occurrences per slice of the window, as bars: a bar per slice, an empty
 * slice a hairline, so a failure that stopped reads as stopped and one that
 * began an hour ago reads as new. Counts, not a line: a count between two
 * slices does not exist.
 */
export function TrendBars({ values, label, height = 24, className }: { values: readonly number[]; label: string; height?: number; className?: string }) {
  if (values.length === 0) return null
  const top = Math.max(1, ...values)
  const gap = 1
  const bar = 4
  const width = values.length * (bar + gap) - gap
  return (
    <svg className={className ? `trend-bars ${className}` : 'trend-bars'} viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" role="img" aria-label={label}>
      {values.map((value, i) => {
        const h = value > 0 ? Math.max(2, (value / top) * height) : 1
        return <rect key={i} x={i * (bar + gap)} y={height - h} width={bar} height={h} rx={1} className={value > 0 ? 'trend-bar' : 'trend-bar is-empty'} />
      })}
    </svg>
  )
}
