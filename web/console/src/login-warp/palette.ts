/*
 * The tunnel's colours, read out of tokens.css.
 *
 * A shader takes numbers, not custom properties, so the palette is resolved
 * once when the scene mounts. There is deliberately no fallback colour here:
 * a fallback is how a screen drifts off-palette unnoticed. If a token is
 * missing the scene does not start and the CSS tunnel is shown instead —
 * which is itself drawn from the tokens.
 */

export type RGB = [number, number, number]

/** Role → token. The roles are what the shader means; the tokens are what the
 *  design system calls them. */
export const WARP_TOKENS = {
  /** Space past the tunnel's mouth, and the page's own ground. */
  void: '--bg-void',
  /** The tunnel's walls between the lights. */
  deep: '--warp-deep',
  cyan: '--warp-cyan',
  violet: '--warp-violet',
  magenta: '--warp-magenta',
  gold: '--warp-gold',
  /** The far end: near white, faintly violet. */
  core: '--warp-core',
  error: '--error',
} as const

export type WarpPalette = Record<keyof typeof WARP_TOKENS, RGB>

/** `#rgb` or `#rrggbb` → 0..1 channels. tokens.css writes its solid colours in
 *  hex, so that one form is all this needs to read. */
export function parseHex(value: string): RGB | null {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim())
  if (!match) return null
  const hex = match[1].length === 3 ? [...match[1]].map((c) => c + c).join('') : match[1]
  return [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255) as RGB
}

export function warpPalette(): WarpPalette | null {
  const style = getComputedStyle(document.documentElement)
  const out: Partial<WarpPalette> = {}
  for (const [role, token] of Object.entries(WARP_TOKENS) as [keyof WarpPalette, string][]) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out[role] = rgb
  }
  return out as WarpPalette
}
