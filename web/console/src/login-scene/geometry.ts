/*
 * Where the sun sits on the login screen, and where its loops stand.
 *
 * The sun is a limb, not a ball: a disc much larger than the window, its
 * centre off the right edge on a desktop and over the top on a phone, so what
 * is seen is a curved horizon of burning surface. A whole disc in the middle
 * of the page would be a logo; a horizon is a place.
 *
 * Kept free of three.js and the DOM so the numbers can be tested, and so the
 * CSS fallback and the shader are placed by the same rule — the canvas fades
 * in over the fallback, and a sun that moved as it did would look broken.
 */

/** Centre and radius in CSS pixels, y down, from the viewport's top-left. */
export interface Sun {
  x: number
  y: number
  r: number
}

/** Landscape or portrait decides which edge the sun rises from. A square-ish
 *  window counts as landscape: there is room beside the form before there
 *  is room above it. */
export function sunFor(vw: number, vh: number): Sun {
  if (vw >= vh * 0.9) {
    // The leftmost point of the limb sits a little past half-way across, at
    // three-fifths of the height, so the arc sweeps from the top edge down
    // past the form's right and the eye runs along it to the button.
    const r = vh * 0.86
    return { x: vw * 0.55 + r, y: vh * 0.6, r }
  }
  // Portrait: a horizon hanging over the top fifth, lowest a little right of
  // centre so the curve is not a symmetrical dome over the heading.
  const r = vw * 1.25
  return { x: vw * 0.62, y: vh * 0.2 - r, r }
}

/**
 * The stretch of the limb that is actually on screen, as GL angles (radians,
 * y up, counter-clockwise from +x) — the loops and keystroke flares are
 * placed on it, since a flare on the part of the limb off the edge of the
 * window is a flare nobody sees.
 *
 * Found by walking the circle rather than solved: it is called on resize,
 * the edges it has to intersect are four, and a sampled answer that is off by
 * a degree is still on screen.
 */
export function visibleLimb(sun: Sun, vw: number, vh: number): [number, number] {
  const STEPS = 360
  // Kept a margin inside the edges, so a loop standing at the end of the arc
  // is not cut in half by the window.
  const inside = (angle: number) => {
    const x = sun.x + sun.r * Math.cos(angle)
    const y = sun.y - sun.r * Math.sin(angle)
    return x > vw * 0.04 && x < vw * 0.97 && y > vh * 0.05 && y < vh * 0.95
  }
  // Start the walk from a point known to be off screen, so the longest run
  // is never split across the seam at 2π.
  let start = 0
  for (let i = 0; i < STEPS; i++) {
    if (!inside((i / STEPS) * Math.PI * 2)) {
      start = i
      break
    }
  }
  let best: [number, number] | null = null
  let runFrom = -1
  for (let k = 1; k <= STEPS; k++) {
    const angle = ((start + k) / STEPS) * Math.PI * 2
    if (inside(angle)) {
      if (runFrom < 0) runFrom = angle
      continue
    }
    if (runFrom >= 0) {
      const run: [number, number] = [runFrom, angle - (Math.PI * 2) / STEPS]
      if (!best || run[1] - run[0] > best[1] - best[0]) best = run
      runFrom = -1
    }
  }
  // Nothing on screen (a window so odd the rule above misplaced the sun):
  // face the form anyway, so the scene still has somewhere to put things.
  return best && best[1] > best[0] ? best : [Math.PI * 0.8, Math.PI * 1.2]
}

/** How many loops can stand at once. Three: enough that one is always
 *  somewhere in its life, few enough that none of them is wallpaper. */
export const LOOP_SLOTS = 3

export interface Loop {
  /** Where on the limb it stands (GL angle, radians). */
  angle: number
  /** Half the angle between its two footpoints. */
  halfWidth: number
  /** How high it arches, in units of the sun's radius. */
  height: number
  /** 0..1 over its life: fades up, holds, fades out. */
  glow: number
}

const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
const smooth = (x: number) => {
  const t = clamp01(x)
  return t * t * (3 - 2 * t)
}
/** A repeatable 0..1 from two integers: the same loop for the same cycle, so
 *  a still frame redrawn on resize shows the same sky. */
const hash = (a: number, b: number) => {
  const s = Math.sin(a * 127.1 + b * 311.7) * 43758.5453
  return s - Math.floor(s)
}

/**
 * One coronal loop at time `t`. Each slot lives on its own cycle — lengths
 * that share no small multiple, so the three never rise in step — and is
 * reborn somewhere new on the arc each time round.
 *
 * Slow on purpose: a loop takes a quarter of a minute to rise and die. The
 * page is looked at for the ten seconds it takes to type a password, and in
 * that time the sky should have moved, not performed.
 */
export function coronalLoop(slot: number, t: number, arc: [number, number]): Loop {
  const period = 13 + slot * 4.1
  const offset = slot * 5.3
  const cycle = Math.floor((t + offset) / period)
  const u = (t + offset) / period - cycle

  const span = arc[1] - arc[0]
  const halfWidth = span * (0.045 + hash(cycle, slot + 11) * 0.05)
  const angle = arc[0] + halfWidth + hash(cycle, slot) * (span - 2 * halfWidth)
  // Height follows width, as it does on the sun: a loop is a magnetic field
  // line, and a wide pair of footpoints has a tall arch between them.
  const rise = 0.6 + 0.4 * smooth(u / 0.7)
  const height = 2 * halfWidth * (0.55 + hash(cycle, slot + 23) * 0.35) * rise
  const glow = smooth(u / 0.25) * (1 - smooth((u - 0.6) / 0.4))

  return { angle, halfWidth, height, glow }
}
