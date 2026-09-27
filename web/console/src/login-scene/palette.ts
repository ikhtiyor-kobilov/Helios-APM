/*
 * The eclipse's colours, read out of tokens.css.
 *
 * A shader takes numbers, not custom properties, so the palette is resolved
 * once when the scene mounts. There is deliberately no fallback colour here:
 * a fallback is how a screen drifts off-palette unnoticed (it happened to
 * login.css once already). If a token is missing the scene does not start and
 * the CSS corona is shown instead — which is itself drawn from the tokens.
 */

export type RGB = [number, number, number]

/** Role → token. The roles are what the shader means; the tokens are what the
 *  design system calls them. */
export const ECLIPSE_TOKENS = {
  /** The sky, and the moon's face. */
  void: '--bg-void',
  sky: '--bg-base',
  /** The chromosphere — the thin white-gold ring right at the limb. */
  core: '--solar-100',
  inner: '--solar-300',
  corona: '--solar-500',
  outer: '--solar-700',
  /** Spans in flight: telemetry is the console's cool colour, and it turns
   *  gold only as it reaches the sun. */
  span: '--plasma-300',
  /** Faint starlight, and the moon's earthshine rim. */
  star: '--lunar-300',
  error: '--error',
} as const

export type EclipsePalette = Record<keyof typeof ECLIPSE_TOKENS, RGB>

/** `#rgb` or `#rrggbb` → 0..1 channels. tokens.css writes its solid colours in
 *  hex, so that one form is all this needs to read. */
export function parseHex(value: string): RGB | null {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim())
  if (!match) return null
  const hex = match[1].length === 3 ? [...match[1]].map((c) => c + c).join('') : match[1]
  return [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255) as RGB
}

export function eclipsePalette(): EclipsePalette | null {
  const style = getComputedStyle(document.documentElement)
  const out: Partial<EclipsePalette> = {}
  for (const [role, token] of Object.entries(ECLIPSE_TOKENS) as [keyof EclipsePalette, string][]) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out[role] = rgb
  }
  return out as EclipsePalette
}
