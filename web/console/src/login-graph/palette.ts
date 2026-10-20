/*
 * The service graph's colours, read out of tokens.css.
 *
 * A shader takes numbers, not custom properties, so the palette is resolved
 * once when the scene mounts. There is deliberately no fallback colour here:
 * a fallback is how a screen drifts off-palette unnoticed. If a token is
 * missing the scene does not start and the CSS picture is shown instead —
 * which is itself drawn from the tokens.
 */

export type RGB = [number, number, number]

/** Role → token. The roles are what the shaders mean; the tokens are what the
 *  design system calls them. */
export const GRAPH_TOKENS = {
  /** Normal traffic, gateways, the lines between services. */
  blue: '--graph-blue',
  /** Services and the particles on them. */
  cyan: '--graph-cyan',
  /** The hot centre of a node, databases' cores. */
  ice: '--graph-ice',
  /** Golden routes: traced requests, causal paths. */
  gold: '--graph-gold',
  /** A failing service and the wave it sends to its callers. */
  red: '--graph-red',
  /** Third parties, far behind. */
  haze: '--graph-haze',
} as const

export type GraphPalette = Record<keyof typeof GRAPH_TOKENS, RGB>

/** `#rgb` or `#rrggbb` → 0..1 channels. tokens.css writes its solid colours in
 *  hex, so that one form is all this needs to read. */
export function parseHex(value: string): RGB | null {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim())
  if (!match) return null
  const hex = match[1].length === 3 ? [...match[1]].map((c) => c + c).join('') : match[1]
  return [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255) as RGB
}

export function graphPalette(): GraphPalette | null {
  const style = getComputedStyle(document.documentElement)
  const out: Partial<GraphPalette> = {}
  for (const [role, token] of Object.entries(GRAPH_TOKENS) as [keyof GraphPalette, string][]) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out[role] = rgb
  }
  return out as GraphPalette
}
