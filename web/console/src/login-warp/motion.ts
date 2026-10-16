/*
 * What the warp tunnel behind the login form is doing, as numbers.
 *
 * Kept apart from the WebGL code on purpose: this is the part with decisions
 * in it — how fast, how bright, how long — and it is the part a test can
 * reach. jsdom has no WebGL, so everything that can be said without a GPU is
 * said here and the scene only copies these values into uniforms.
 *
 * Two kinds of change are modelled differently:
 *
 *  - a phase is a *mood* the tunnel eases towards and stays in (idle, typing,
 *    waiting on the server). Eased, because a snap from one speed to another
 *    reads as a dropped frame rather than a reaction.
 *  - the opening, a refusal, a keystroke and a success are *events* with a
 *    fixed shape in time, started when they happen and finished whatever the
 *    phase does next.
 */

export type WarpPhase = 'idle' | 'focus' | 'submitting' | 'error' | 'success'

export interface Mood {
  /** Travel speed down the tunnel, as a multiple of the resting rate. */
  speed: number
  /** How bright the rings and streaks burn. */
  glow: number
  /** How far the tunnel's walls twist around its axis. */
  twist: number
}

const MOODS: Record<WarpPhase, Mood> = {
  idle: { speed: 1, glow: 1, twist: 1 },
  // Somebody is typing: the page stops competing for their eyes — slower and
  // a little dimmer, never stopped, so it is still plainly alive.
  focus: { speed: 0.55, glow: 0.82, twist: 0.6 },
  // The request is in flight: the ship spools up. Visible progress without a
  // spinner, and it is the run-up the success jump starts from.
  submitting: { speed: 3.2, glow: 1.25, twist: 1.6 },
  // The tint carries the refusal (errorTint); the mood is back to typing,
  // because typing is what happens next.
  error: { speed: 0.55, glow: 0.82, twist: 0.6 },
  // The jump takes over during success; the mood only has to not fight it.
  success: { speed: 4, glow: 1.4, twist: 2 },
}

export function moodFor(phase: WarpPhase): Mood {
  return MOODS[phase]
}

/** Time constant of the easing between moods, in seconds. */
const MOOD_TAU = 0.45

/** One frame of exponential easing towards `target`. Frame-rate independent,
 *  and it cannot overshoot however long the frame was — which matters when a
 *  backgrounded tab comes back with a multi-second delta. */
export function approach(current: Mood, target: Mood, dt: number): Mood {
  const k = 1 - Math.exp(-Math.max(0, dt) / MOOD_TAU)
  return {
    speed: current.speed + (target.speed - current.speed) * k,
    glow: current.glow + (target.glow - current.glow) * k,
    twist: current.twist + (target.twist - current.twist) * k,
  }
}

/** How long the success sequence runs before the console is navigated to.
 *  Under a second: this plays on every sign-in, and the fifth time somebody
 *  sees it during an incident it must still not be in their way. */
export const SUCCESS_MS = 950

/** How long the tunnel takes to open when the page loads. */
export const OPEN_S = 1.6

const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
const smooth = (x: number) => {
  const t = clamp01(x)
  return t * t * (3 - 2 * t)
}

/** The opening: the tunnel brightens out of black from its far end. Ease-out,
 *  so it settles into place instead of landing with a bump. */
export function openCurve(elapsed: number): number {
  const t = clamp01(elapsed / OPEN_S)
  return 1 - Math.pow(1 - t, 3)
}

/** A refusal: the walls redden in 150 ms and cool over the next second and a
 *  half. No shake, no flash — the message says what happened; the tunnel
 *  only agrees with it. */
export function errorTint(elapsed: number): number {
  if (elapsed <= 0 || elapsed >= 1.7) return 0
  if (elapsed < 0.15) return smooth(elapsed / 0.15)
  return 1 - smooth((elapsed - 0.15) / 1.55)
}

/** How long one keystroke's ring takes to travel from the far end of the
 *  tunnel out past the edge of the screen. */
export const PULSE_S = 1.1

/** A keystroke: a ring of light leaves the vanishing point and rushes out
 *  towards the viewer. Returned as the ring's radius in screen units (0 at
 *  the centre, ~1.6 past the corners) and its brightness. Driven by the key
 *  event, never the value, so it tells an onlooker nothing the password
 *  field's own dots do not. */
export function pulseRing(elapsed: number): { radius: number; glow: number } {
  if (elapsed < 0 || elapsed >= PULSE_S) return { radius: 0, glow: 0 }
  const t = elapsed / PULSE_S
  // Accelerating outwards, as anything coming down a tunnel at you would.
  const radius = 0.04 + 1.6 * t * t
  const glow = elapsed < 0.05 ? smooth(elapsed / 0.05) : 1 - smooth(t)
  return { radius, glow }
}

/** The success sequence: the stars stretch into lines — slowly, then all at
 *  once — the centre flares white, and the last third fades so the console
 *  arrives out of light rather than cutting in over a moving picture. */
export function jumpCurve(elapsed: number): { stretch: number; flash: number; fade: number } {
  // Not started is "since forever" to the scene (successAt = -Infinity), and
  // must read as no jump at all — not as a jump long finished, which is a
  // screen faded to black.
  if (!(elapsed > 0) || !Number.isFinite(elapsed)) return { stretch: 0, flash: 0, fade: 0 }
  const end = SUCCESS_MS / 1000
  const s = clamp01(elapsed / (end * 0.75))
  const stretch = s * s * s
  const flash = smooth((elapsed - end * 0.45) / (end * 0.4))
  const fade = smooth((elapsed - end * 0.7) / (end * 0.3))
  return { stretch, flash, fade }
}
