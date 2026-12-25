/*
 * The heatmap's colour scale and its labels.
 *
 * A heatmap is the one chart here where colour is the data rather than a
 * shortcut, so the ramp is a single hue with intensity carrying the count: a
 * rainbow ramp invents boundaries the data does not have, and reads as
 * categories to anyone who has seen one before.
 *
 * Failures shift the hue toward the error colour instead of getting their own
 * ramp. A cell is not "slow or failing"; it is some of both, and the two
 * questions are asked at the same moment.
 */

import { formatDurationNs } from '../lib/format'

/** Hues, in degrees, of --secondary-500 and --error in tokens.css. They are
 *  duplicated here rather than read from CSS because this function runs in a
 *  test with no stylesheet, and a colour that silently becomes transparent in
 *  a test is a chart nobody checks. */
const CALM_HUE = 199
const ERROR_HUE = 350

/** The floor keeps a cell with one sample visible: an occupied cell that looks
 *  empty is worse than no heatmap, because the empty band reads as "nothing
 *  was ever this slow". */
const MIN_ALPHA = 0.14
const MAX_ALPHA = 0.95

/** Intensity of one cell against the busiest one.
 *
 *  Counts are log-scaled: one cell usually holds most of the traffic, and on a
 *  linear scale every other cell in the distribution would be the same
 *  invisible shade. */
export function heatIntensity(count: number, max: number): number {
  if (count <= 0 || max <= 0) return 0
  if (count >= max) return 1
  return Math.log1p(count) / Math.log1p(max)
}

/** The fill for one cell. `errorRatio` is the share of its spans that failed. */
export function heatColor(count: number, max: number, errorRatio = 0): string {
  const intensity = heatIntensity(count, max)
  if (intensity <= 0) return 'transparent'

  const ratio = Math.min(Math.max(errorRatio, 0), 1)
  const hue = Math.round(CALM_HUE + (ERROR_HUE - CALM_HUE) * ratio)
  const alpha = (MIN_ALPHA + (MAX_ALPHA - MIN_ALPHA) * intensity).toFixed(3)
  // Saturation climbs with intensity as well: a busy cell should look solid
  // rather than merely darker, which is the difference a reader sees first.
  const saturation = Math.round(60 + 30 * intensity)
  return `hsl(${hue} ${saturation}% 55% / ${alpha})`
}

/** The label of one duration band, as "1.0 ms – 3.2 ms". */
export function formatBand(lowNs: number, highNs: number): string {
  return `${formatDurationNs(lowNs)} – ${formatDurationNs(highNs)}`
}

/** The legend's stops: the counts the reader can calibrate against, from one
 *  to the busiest cell. Duplicates are dropped, so a heatmap whose busiest
 *  cell holds three samples gets three stops and not five identical ones. */
export function legendStops(max: number, count = 4): number[] {
  if (max <= 0) return []

  const stops: number[] = []
  for (let i = 1; i <= count; i += 1) {
    // Spaced on the same log scale the colours use, so equal steps in the
    // legend are equal steps in shade.
    const value = Math.round(Math.expm1((Math.log1p(max) * i) / count))
    if (value > 0 && !stops.includes(value)) stops.push(value)
  }
  return stops
}
