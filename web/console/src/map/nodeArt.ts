/*
 * Drawing a node.
 *
 * This is a 2D canvas rather than the WebGL layer under it, and that is a
 * deliberate trade. A card carries a name, a monogram, three numbers and a
 * silhouette; doing that in GL means a glyph atlas, and a glyph atlas at forty
 * nodes buys nothing but a second text renderer that has to be kept in step
 * with the browser's. The edges stay in GL, where there are thousands of
 * vertices and a flow animation that has to run every frame.
 *
 * Everything here is written in *screen* pixels. The caller has already
 * projected the node's world position and multiplied its world size by the
 * camera scale, which is what lets a card keep its proportions through a zoom
 * while its text stays hinted by the browser at whatever size it lands on.
 */

import type { Health } from '../lib/health'
import type { EntityShape, Technology } from './technology'

/*
 * How much of a card survives being zoomed out.
 *
 * Past a point the three numbers inside are smaller than they are readable and
 * all they add is grey noise, so they go, then the name goes, and what is left
 * is a coloured mark that still says where the node is and how it is doing.
 * The thresholds are in drawn width rather than in camera scale so a big node
 * keeps its detail slightly longer than a small one, which is the right way
 * round — it is the busy service somebody is looking for.
 */
export type NodeDetail = 'full' | 'compact' | 'dot'

export function nodeDetail(drawnWidth: number, emphasised: boolean): NodeDetail {
  // A focused node keeps everything at any zoom: it was chosen, and a
  // selection that becomes an anonymous dot is a selection nobody can read.
  if (emphasised) return 'full'
  if (drawnWidth >= 104) return 'full'
  if (drawnWidth >= 54) return 'compact'
  return 'dot'
}

export interface CardInk {
  bg: string
  bgRaised: string
  line: string
  fg: string
  fgMuted: string
  fgFaint: string
  shadow: string
  font: string
  mono: string
  health: Record<Health, string>
  severity: Record<'info' | 'warning' | 'critical', string>
}

/*
 * A 2D context takes colour strings, not custom properties, so the palette is
 * read out of the stylesheet once and cached.
 *
 * Cached rather than read per frame: getComputedStyle forces style resolution
 * and this runs inside the draw loop. The tokens are static — the console is
 * dark only, by design — so one read is the whole story.
 */
let inkCache: CardInk | null = null

export function cardPalette(): CardInk {
  if (inkCache) return inkCache
  const style = getComputedStyle(document.documentElement)
  const token = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback

  inkCache = {
    bg: token('--bg-panel', '#11151d'),
    bgRaised: token('--bg-raised', '#171c26'),
    line: token('--line', '#232a38'),
    fg: token('--fg', '#e8ebf2'),
    fgMuted: token('--fg-muted', '#98a1b6'),
    fgFaint: token('--fg-faint', '#626d84'),
    shadow: token('--bg-void', '#07090d'),
    font: token('--font-sans', 'ui-sans-serif, system-ui, sans-serif'),
    mono: token('--font-mono', 'ui-monospace, monospace'),
    health: {
      critical: token('--crit', '#f43f5e'),
      error: token('--error', '#fb7185'),
      warn: token('--warn', '#fbbf24'),
      ok: token('--ok', '#34d399'),
      idle: token('--idle', '#64748b'),
    },
    severity: {
      critical: token('--crit', '#f43f5e'),
      warning: token('--warn', '#fbbf24'),
      info: token('--plasma-500', '#38bdf8'),
    },
  }
  return inkCache
}

export interface CardMetrics {
  /** Throughput, already formatted — "1.2k/s". */
  rate: string
  /** Error share, already formatted, and whether it is worth colouring. */
  errors: string
  failing: boolean
  /** Tail latency, already formatted. */
  latency: string
}

export interface CardSpec {
  name: string
  tech: Technology
  health: Health
  metrics: CardMetrics
  /** Screen-space centre and size. */
  x: number
  y: number
  width: number
  height: number
  /** 0 normal, 1 hovered, 2 selected. */
  state: 0 | 1 | 2
  dim: boolean
  /** Share of the busiest node's traffic, 0..1, drawn as the bar along the
   *  bottom edge. Volume is the one fact a card cannot spare a line for and
   *  cannot afford to leave out. */
  load: number
}

/**
 * Draws one node.
 *
 * Order matters: the glow is under the body so it reads as light coming off
 * the card rather than as a second border, and the body is opaque so an edge
 * passing behind it is cut rather than showing through the text.
 */
export function drawNodeCard(ctx: CanvasRenderingContext2D, ink: CardInk, card: CardSpec): void {
  const detail = nodeDetail(card.width, card.state > 0)
  const hue = ink.health[card.health]

  ctx.save()
  if (card.dim) ctx.globalAlpha = 0.28

  if (detail === 'dot') {
    drawDot(ctx, card, hue)
    ctx.restore()
    return
  }

  const w = card.width
  const h = detail === 'compact' ? card.height * 0.62 : card.height
  const left = card.x - w / 2
  const top = card.y - h / 2
  const radius = Math.min(10, h * 0.22)

  // Light, not a border. Only where it means something: a node that is fine
  // and unselected gets none, so the glow on the screen is always the thing to
  // look at rather than a decoration every node wears.
  const glow = card.state > 0 ? 18 : card.health === 'ok' || card.health === 'idle' ? 0 : 14
  if (glow > 0) {
    ctx.shadowColor = hue
    ctx.shadowBlur = glow
  }

  roundRect(ctx, left, top, w, h, radius)
  ctx.fillStyle = card.state === 2 ? ink.bgRaised : ink.bg
  ctx.fill()
  ctx.shadowBlur = 0

  // The health bar runs the full height down the leading edge rather than
  // ringing the card: a ring competes with the selection outline, and a reader
  // scanning a column of nodes is scanning their left edges.
  ctx.save()
  roundRect(ctx, left, top, w, h, radius)
  ctx.clip()
  ctx.fillStyle = hue
  ctx.fillRect(left, top, Math.max(3, w * 0.022), h)

  // The traffic bar, along the bottom, inside the same clip so it follows the
  // rounded corners.
  if (card.load > 0) {
    ctx.globalAlpha = (card.dim ? 0.28 : 1) * 0.5
    ctx.fillStyle = hue
    ctx.fillRect(left, top + h - 2.5, w * clamp01(card.load), 2.5)
    ctx.globalAlpha = card.dim ? 0.28 : 1
  }
  ctx.restore()

  ctx.strokeStyle = card.state > 0 ? hue : ink.line
  ctx.lineWidth = card.state === 2 ? 2 : 1
  roundRect(ctx, left, top, w, h, radius)
  ctx.stroke()

  const padding = Math.max(7, w * 0.055)
  const iconSize = Math.min(h * (detail === 'compact' ? 0.56 : 0.42), 26)
  const iconX = left + padding + iconSize / 2
  const iconY = detail === 'compact' ? card.y : top + h * 0.34

  drawGlyph(ctx, ink, card.tech, iconX, iconY, iconSize)

  const textLeft = iconX + iconSize / 2 + padding * 0.7
  const textRight = left + w - padding
  const available = Math.max(10, textRight - textLeft)

  ctx.textAlign = 'left'
  ctx.textBaseline = 'middle'

  const nameSize = Math.max(9, Math.min(13.5, h * 0.235))
  ctx.font = `${card.state > 0 ? '650' : '600'} ${nameSize}px ${ink.font}`
  ctx.fillStyle = card.state > 0 ? ink.fg : ink.fg
  ctx.fillText(ellipsis(ctx, card.name, available), textLeft, detail === 'compact' ? card.y : top + h * 0.33)

  if (detail === 'compact') {
    ctx.restore()
    return
  }

  // The three numbers. Drawn as one baseline with two separators rather than
  // as three columns: a column layout has to reserve width for the widest
  // possible value on every card, and most cards then look mostly empty.
  // Throughput leads the line and is drawn brighter and heavier than the
  // two beside it: it is the number a reader compares across cards, and at
  // the old 8.5 px floor in the muted colour it was the one nobody could read.
  const metricSize = Math.max(10.5, Math.min(13, h * 0.21))
  const metricY = top + h * 0.7
  ctx.font = `600 ${metricSize}px ${ink.mono}`

  let cursor = textLeft
  cursor = drawChip(ctx, card.metrics.rate, cursor, metricY, ink.fg, textRight)
  ctx.font = `${metricSize}px ${ink.mono}`
  cursor = drawSeparator(ctx, ink, cursor, metricY, textRight)
  cursor = drawChip(
    ctx,
    card.metrics.errors,
    cursor,
    metricY,
    card.metrics.failing ? hue : ink.fgFaint,
    textRight,
  )
  cursor = drawSeparator(ctx, ink, cursor, metricY, textRight)
  drawChip(ctx, card.metrics.latency, cursor, metricY, ink.fgMuted, textRight)

  ctx.restore()
}

/** The mark that replaces a card once it is too small to hold anything. */
function drawDot(ctx: CanvasRenderingContext2D, card: CardSpec, hue: string): void {
  const size = Math.max(5, card.height * 0.36)
  roundRect(ctx, card.x - size / 2, card.y - size / 2, size, size, size * 0.3)
  ctx.fillStyle = hue
  ctx.fill()
}

function drawChip(
  ctx: CanvasRenderingContext2D,
  text: string,
  x: number,
  y: number,
  color: string,
  limit: number,
): number {
  const width = ctx.measureText(text).width
  // Silently dropped rather than clipped: half a number is a number nobody can
  // read and everybody can misread.
  if (x + width > limit) return limit + 1
  ctx.fillStyle = color
  ctx.fillText(text, x, y)
  return x + width
}

function drawSeparator(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  x: number,
  y: number,
  limit: number,
): number {
  return drawChip(ctx, ' · ', x, y, ink.fgFaint, limit)
}

/**
 * The throughput of one edge, written on the edge.
 *
 * A pill at the midpoint, drawn only where it can be read: a related edge,
 * long enough on screen to hold its own label. Without it the only way to
 * learn how much one service calls another was to open the panel, and edge
 * width alone cannot say "3/min" from "40/s".
 */
export function drawEdgeLabel(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  text: string,
  ax: number,
  ay: number,
  bx: number,
  by: number,
  color: string,
): void {
  const length = Math.hypot(bx - ax, by - ay)
  ctx.save()
  ctx.font = `600 11px ${ink.mono}`
  const width = ctx.measureText(text).width + 10
  if (length < width + 24) {
    ctx.restore()
    return
  }
  const x = (ax + bx) / 2
  const y = (ay + by) / 2
  roundRect(ctx, x - width / 2, y - 9, width, 18, 9)
  ctx.fillStyle = ink.bg
  ctx.globalAlpha = 0.92
  ctx.fill()
  ctx.globalAlpha = 1
  ctx.strokeStyle = color
  ctx.lineWidth = 1
  ctx.stroke()
  ctx.fillStyle = ink.fg
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillText(text, x, y + 0.5)
  ctx.restore()
}

/*
 * The five silhouettes.
 *
 * They are drawn rather than loaded because a service map is not a place to
 * ship two dozen trademarked logos, and because a shape that is generated can
 * be redrawn at whatever size the zoom lands on without a sprite sheet. The
 * category is carried by the outline and the product by the two letters inside
 * it, which is the split that survives being shrunk: the outline is still
 * legible at 10 pixels, the letters are not, and at 10 pixels "it is a
 * database" is the part that still matters.
 */
function drawGlyph(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  tech: Technology,
  x: number,
  y: number,
  size: number,
): void {
  ctx.save()
  ctx.lineWidth = Math.max(1, size * 0.07)
  ctx.strokeStyle = tech.accent
  ctx.fillStyle = withAlpha(tech.accent, 0.14)

  drawShape(ctx, tech.shape, x, y, size)

  // The monogram only once there is room for it. Below this it is two grey
  // smudges that make the outline harder to read rather than easier.
  if (size >= 17) {
    ctx.fillStyle = tech.accent
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.font = `700 ${size * 0.4}px ${ink.font}`
    ctx.fillText(tech.mono, x, y + size * (tech.shape === 'database' ? 0.04 : 0.01))
  }
  ctx.restore()
}

/** The outline for one category, centred on (x, y) and fitting inside `size`. */
function drawShape(
  ctx: CanvasRenderingContext2D,
  shape: EntityShape,
  x: number,
  y: number,
  size: number,
): void {
  const half = size / 2

  switch (shape) {
    case 'database': {
      // A cylinder seen from the side: the drawing everybody already reads as
      // stored data, and the one shape on this map with a curved top.
      const rx = half * 0.86
      const ry = half * 0.3
      const top = y - half * 0.78
      const bottom = y + half * 0.62

      ctx.beginPath()
      ctx.moveTo(x - rx, top)
      ctx.lineTo(x - rx, bottom)
      ctx.ellipse(x, bottom, rx, ry, 0, Math.PI, 0, true)
      ctx.lineTo(x + rx, top)
      ctx.ellipse(x, top, rx, ry, 0, 0, Math.PI * 2)
      ctx.closePath()
      ctx.fill()
      ctx.stroke()

      // The second band, which is what makes it a stack rather than a tube.
      ctx.beginPath()
      ctx.ellipse(x, top + ry * 1.1, rx, ry, 0, 0, Math.PI)
      ctx.stroke()
      return
    }

    case 'cache': {
      // The same cylinder, lying down and split: a cache is storage that is
      // not the source of truth, and the broken outline says so.
      ctx.beginPath()
      ctx.ellipse(x, y, half * 0.84, half * 0.62, 0, 0, Math.PI * 2)
      ctx.fill()
      ctx.stroke()

      ctx.beginPath()
      ctx.moveTo(x - half * 0.42, y + half * 0.26)
      ctx.lineTo(x - half * 0.06, y - half * 0.22)
      ctx.lineTo(x + half * 0.42, y - half * 0.22)
      ctx.stroke()
      return
    }

    case 'queue': {
      // Three bars waiting in line, which is what a queue is.
      const barWidth = size * 0.19
      const gap = size * 0.1
      const height = size * 0.74
      let left = x - (barWidth * 3 + gap * 2) / 2
      for (let i = 0; i < 3; i++) {
        roundRect(ctx, left, y - height / 2, barWidth, height, barWidth * 0.25)
        ctx.fill()
        ctx.stroke()
        left += barWidth + gap
      }
      return
    }

    case 'external': {
      // A circle with a meridian: something outside this estate, reached over
      // a network, that nobody here instruments.
      ctx.beginPath()
      ctx.arc(x, y, half * 0.8, 0, Math.PI * 2)
      ctx.fill()
      ctx.stroke()

      ctx.beginPath()
      ctx.ellipse(x, y, half * 0.34, half * 0.8, 0, 0, Math.PI * 2)
      ctx.stroke()
      ctx.beginPath()
      ctx.moveTo(x - half * 0.8, y)
      ctx.lineTo(x + half * 0.8, y)
      ctx.stroke()
      return
    }

    default: {
      // A rounded square: a process, running code somebody here wrote.
      roundRect(ctx, x - half * 0.82, y - half * 0.82, half * 1.64, half * 1.64, half * 0.34)
      ctx.fill()
      ctx.stroke()
      return
    }
  }
}

/*
 * A ring for "somebody is being paged about this", a triangle for "this was
 * deployed during the window you are looking at".
 *
 * Both sit on the card's top-right corner rather than inside it: the inside is
 * the node's own description, and a badge painted over it would be a second
 * thing competing to say what the node's state is.
 */
export interface NodeBadges {
  severity: 'info' | 'warning' | 'critical' | null
  deployed: boolean
}

export function drawBadges(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  badges: NodeBadges,
  card: Pick<CardSpec, 'x' | 'y' | 'width' | 'height' | 'dim'>,
  detail: NodeDetail,
): void {
  const h = detail === 'compact' ? card.height * 0.62 : card.height
  const size = detail === 'dot' ? 4.5 : Math.max(4.5, Math.min(7, h * 0.13))
  const right = detail === 'dot' ? card.x + card.height * 0.2 : card.x + card.width / 2
  const top = detail === 'dot' ? card.y - card.height * 0.2 : card.y - h / 2

  ctx.save()
  if (card.dim) ctx.globalAlpha = 0.28

  if (badges.severity) {
    ctx.beginPath()
    ctx.arc(right - size, top, size, 0, Math.PI * 2)
    ctx.strokeStyle = ink.severity[badges.severity]
    ctx.lineWidth = 2
    ctx.stroke()
  }

  if (badges.deployed) {
    // Left of the alert ring when both are there, at a fixed size: a deploy is
    // not more important on a busier service.
    const cx = right - size - (badges.severity ? size * 2.6 : 0)
    ctx.beginPath()
    ctx.moveTo(cx, top - size)
    ctx.lineTo(cx + size, top + size * 0.8)
    ctx.lineTo(cx - size, top + size * 0.8)
    ctx.closePath()
    ctx.fillStyle = ink.fg
    ctx.strokeStyle = ink.shadow
    ctx.lineWidth = 1.5
    ctx.stroke()
    ctx.fill()
  }
  ctx.restore()
}

/* --- small helpers --------------------------------------------------------- */

/** Shortens text to fit, with a real ellipsis. Returns the original when it
 *  already fits, so the common case measures once and copies nothing. */
function ellipsis(ctx: CanvasRenderingContext2D, text: string, limit: number): string {
  if (ctx.measureText(text).width <= limit) return text

  let low = 0
  let high = text.length
  while (low < high) {
    const middle = Math.ceil((low + high) / 2)
    if (ctx.measureText(`${text.slice(0, middle)}…`).width <= limit) low = middle
    else high = middle - 1
  }
  return low === 0 ? '' : `${text.slice(0, low)}…`
}

function roundRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  width: number,
  height: number,
  radius: number,
): void {
  const r = Math.max(0, Math.min(radius, width / 2, height / 2))
  ctx.beginPath()
  ctx.moveTo(x + r, y)
  ctx.arcTo(x + width, y, x + width, y + height, r)
  ctx.arcTo(x + width, y + height, x, y + height, r)
  ctx.arcTo(x, y + height, x, y, r)
  ctx.arcTo(x, y, x + width, y, r)
  ctx.closePath()
}

/** A hex colour at an alpha. The accents are hex literals in one file, so this
 *  parses that one form rather than pulling in a colour library. */
export function withAlpha(hex: string, alpha: number): string {
  const value = hex.replace('#', '')
  const full = value.length === 3 ? value.split('').map((c) => c + c).join('') : value
  const r = parseInt(full.slice(0, 2), 16)
  const g = parseInt(full.slice(2, 4), 16)
  const b = parseInt(full.slice(4, 6), 16)
  if ([r, g, b].some(Number.isNaN)) return hex
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

function clamp01(value: number): number {
  return value < 0 ? 0 : value > 1 ? 1 : value
}
