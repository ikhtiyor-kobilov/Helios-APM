import { skyPhase } from './sky'

/*
 * The arithmetic behind the console's sky: where the sun is, which theme the
 * reader gets, and how many pixels the sky may cost. Pure, so every one of
 * these is a unit test rather than a screenshot.
 */

export type ThemeChoice = 'auto' | 'day' | 'night'
export type Theme = 'day' | 'night'

export const THEME_CHOICES: readonly ThemeChoice[] = ['auto', 'day', 'night']

export function isThemeChoice(value: unknown): value is ThemeChoice {
  return typeof value === 'string' && (THEME_CHOICES as readonly string[]).includes(value)
}

/**
 * The theme for a choice at a moment.
 *
 * Only the day phase is light. Dawn and dusk are dark on purpose: at six in
 * the morning the room is still dark, and a white console at that hour is the
 * glare the night theme exists to spare.
 */
export function themeFor(choice: ThemeChoice, at: Date): Theme {
  if (choice !== 'auto') return choice
  return skyPhase(at) === 'day' ? 'day' : 'night'
}

/**
 * The hour the sky is drawn at, as a fraction (13.5 is half past one).
 *
 * Auto is the reader's own clock. A forced theme keeps the real hour when it
 * already agrees with it, and otherwise pins a representative one — late
 * morning for day, past midnight for night — so "Day" at 23:00 is a day sky
 * and not a midnight one under a light console.
 */
export function skyHour(choice: ThemeChoice, at: Date): number {
  const hour = at.getHours() + at.getMinutes() / 60
  if (choice === 'auto' || themeFor('auto', at) === choice) return hour
  return choice === 'day' ? 10.5 : 0.5
}

/**
 * How high the sun stands, from -1 (local midnight) through 0 (06:00 and
 * 18:00) to 1 (noon). A sine of the hour rather than a real ephemeris, for the
 * reason sky.ts gives: the true one needs a latitude, and a permission prompt
 * to colour a background is not worth the half hour it would correct.
 */
export function sunElevation(hour: number): number {
  return Math.sin((Math.PI * (hour - 6)) / 12)
}

/**
 * Where the sun sits on the screen, in the shader's coordinates (0..1, y up).
 * It crosses from left (east, morning) to right (west, evening) and climbs
 * with its elevation, high enough by mid-morning to stand behind the top bar
 * rather than peer over a row of cards; below the horizon it keeps going so
 * the afterglow stays on the side it set on.
 */
export function sunPosition(hour: number): { x: number; y: number } {
  const across = (((hour - 6) % 24) + 24) % 24 / 12
  const x = 0.08 + 0.84 * Math.min(1, Math.max(0, across))
  return { x, y: 0.56 + 0.42 * sunElevation(hour) }
}

/**
 * The sky's drawing-buffer size for a viewport.
 *
 * The sky holds nothing finer than a cloud's edge, so it is drawn at a fixed
 * pixel budget and stretched; what made the aurora look like a grid of tiles
 * was detail finer than a drawn pixel, not the stretch. A budget rather than
 * a fixed fraction keeps a 4K screen as cheap as a laptop's and lets a small
 * window draw at full size. The device pixel ratio is ignored on purpose: a
 * retina screen does not make a gradient any sharper.
 */
export function skyBufferSize(cssWidth: number, cssHeight: number, budget = 240_000): { width: number; height: number } {
  const area = Math.max(1, cssWidth * cssHeight)
  const scale = Math.min(1, Math.sqrt(budget / area))
  return {
    width: Math.max(1, Math.round(cssWidth * scale)),
    height: Math.max(1, Math.round(cssHeight * scale)),
  }
}

export interface Star {
  x: number
  y: number
  /** Radius in CSS pixels. */
  r: number
  /** 0..1 */
  alpha: number
  /** Drawn on the layer that twinkles. */
  bright: boolean
}

/* mulberry32: a few lines, and the same sky on every reload of a screen. */
function random(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/**
 * A field of stars for a viewport, in CSS pixels.
 *
 * One star per ~4 600 px² — about 450 on a 1080p screen — thinning toward the
 * horizon, where a real sky's are lost in the haze. Faint stars far
 * outnumber bright ones (a power law, as in the real sky), and only the bright
 * eighth twinkle.
 */
export function starField(width: number, height: number, seed = 0x5eed): Star[] {
  const next = random(seed)
  const count = Math.round((width * height) / 4600)
  const stars: Star[] = []
  for (let i = 0; i < count; i++) {
    const x = next() * width
    // sqrt bunches them toward the top of the screen.
    const y = Math.sqrt(next()) * height
    const magnitude = Math.pow(next(), 3)
    stars.push({
      x,
      y: height - y,
      r: 0.45 + magnitude * 1.15,
      alpha: 0.35 + magnitude * 0.65,
      bright: magnitude > 0.42,
    })
  }
  return stars
}
