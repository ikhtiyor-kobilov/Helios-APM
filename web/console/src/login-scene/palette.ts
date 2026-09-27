/*
 * The sun's colours, read out of tokens.css.
 *
 * A shader takes numbers, not custom properties, so the palette is resolved
 * once when the scene mounts. There is deliberately no fallback colour here:
 * a fallback is how a screen drifts off-palette unnoticed (it happened to
 * login.css once already). If a token is missing the scene does not start and
 * the CSS sun is shown instead — which is itself drawn from the tokens.
 */

export type RGB = [number, number, number]

/** Role → token. The roles are what the shader means; the tokens are what the
 *  design system calls them. */
export const SOLAR_TOKENS = {
  /** Space, and the page's own ground at its edges. */
  void: '--bg-void',
  sky: '--bg-base',
  /** The surface, hottest to coolest: granule centres are near white, the
   *  lanes between them are the deep amber the button's shadow is. */
  core: '--solar-100',
  inner: '--solar-300',
  surface: '--solar-500',
  deep: '--solar-700',
  /** Limb darkening: the surface seen edge-on is cooler and redder, and the
   *  palette's dusk is exactly that colour. */
  limb: '--sky-dusk',
  /** A few far stars, so the dark half of the page has depth. */
  star: '--lunar-300',
  error: '--error',
} as const

export type SolarPalette = Record<keyof typeof SOLAR_TOKENS, RGB>

/** `#rgb` or `#rrggbb` → 0..1 channels. tokens.css writes its solid colours in
 *  hex, so that one form is all this needs to read. */
export function parseHex(value: string): RGB | null {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim())
  if (!match) return null
  const hex = match[1].length === 3 ? [...match[1]].map((c) => c + c).join('') : match[1]
  return [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255) as RGB
}

export function solarPalette(): SolarPalette | null {
  const style = getComputedStyle(document.documentElement)
  const out: Partial<SolarPalette> = {}
  for (const [role, token] of Object.entries(SOLAR_TOKENS) as [keyof SolarPalette, string][]) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out[role] = rgb
  }
  return out as SolarPalette
}
