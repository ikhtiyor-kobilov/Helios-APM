import { parseHex } from '../login-graph/palette'
import type { MapPalette } from './glscene'

/*
 * The map's colours, read out of tokens.css once when the WebGL map mounts.
 * A shader takes numbers, not custom properties. No fallbacks, for the reason
 * login-graph/palette.ts gives: if a token is missing the WebGL map does not
 * start, and the SVG map — drawn from the same tokens by CSS — is shown.
 */

const MAP_TOKENS: Record<keyof MapPalette, string> = {
  panel: '--bg-panel',
  raised: '--bg-raised',
  faint: '--fg-faint',
  accent: '--accent-500',
  // The colour of a request in flight: the secondary, so the moving dots are
  // plainly data and never read as a status or as the accent.
  flow: '--secondary-500',
  ok: '--ok',
  warn: '--warn',
  error: '--error',
  critical: '--crit',
  idle: '--idle',
}

export function mapPalette(): MapPalette | null {
  const style = getComputedStyle(document.documentElement)
  const out: Partial<MapPalette> = {}
  for (const [role, token] of Object.entries(MAP_TOKENS) as [keyof MapPalette, string][]) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out[role] = rgb
  }
  return out as MapPalette
}
