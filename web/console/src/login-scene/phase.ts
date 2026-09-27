/*
 * What the eclipse behind the login form is doing, as numbers.
 *
 * Kept apart from the three.js scene on purpose: this is the part with
 * decisions in it — how fast, how bright, how long — and it is the part a
 * test can reach. jsdom has no WebGL, so everything that can be said without
 * a GPU is said here and the scene only copies these values into uniforms.
 *
 * Two kinds of change are modelled differently:
 *
 *  - a phase is a *mood* the corona eases towards and stays in (idle,
 *    typing, waiting on the server). Eased, because a snap from one flow
 *    speed to another reads as a glitch rather than a reaction.
 *  - a refusal, a keystroke and a success are *events* with a fixed shape in
 *    time, started when they happen and finished whatever the phase does
 *    next. An error that stayed red for as long as the message stayed on
 *    screen would be scolding somebody who is already retyping.
 */

export type EclipsePhase = 'idle' | 'focus' | 'submitting' | 'error' | 'success'

export interface Mood {
  /** How fast spans fall into the sun, as a multiple of the resting rate. */
  flow: number
  /** How far the corona's streamers reach past the moon's limb. */
  reach: number
  /** Overall corona brightness. */
  heat: number
  /** Amplitude of the slow breathing, so a waiting page is not a still. */
  breath: number
}

const MOODS: Record<EclipsePhase, Mood> = {
  idle: { flow: 1, reach: 1, heat: 1, breath: 1 },
  // Somebody is typing: the page should stop competing for their eyes.
  focus: { flow: 0.55, reach: 0.9, heat: 0.9, breath: 0.5 },
  // The request is in flight, and the spans visibly hurry to meet it.
  submitting: { flow: 3.2, reach: 1.12, heat: 1.4, breath: 0.2 },
  // The flash carries the refusal (errorFlash); the mood is back to typing,
  // because typing is what happens next.
  error: { flow: 0.55, reach: 0.9, heat: 0.9, breath: 0.5 },
  // Totality takes over during success; the mood only has to not fight it.
  success: { flow: 2, reach: 1.2, heat: 1.6, breath: 0.1 },
}

export function moodFor(phase: EclipsePhase): Mood {
  return MOODS[phase]
}

/** Time constant of the easing between moods, in seconds. A third of a second
 *  is fast enough to feel caused by the click, slow enough to be seen. */
const MOOD_TAU = 0.35

/** One frame of exponential easing towards `target`. Frame-rate independent,
 *  and it cannot overshoot however long the frame was — which matters when a
 *  backgrounded tab comes back with a multi-second delta. */
export function approach(current: Mood, target: Mood, dt: number): Mood {
  const k = 1 - Math.exp(-Math.max(0, dt) / MOOD_TAU)
  return {
    flow: current.flow + (target.flow - current.flow) * k,
    reach: current.reach + (target.reach - current.reach) * k,
    heat: current.heat + (target.heat - current.heat) * k,
    breath: current.breath + (target.breath - current.breath) * k,
  }
}

/** How long the success sequence runs before the console is navigated to.
 *  Under a second: this plays on every sign-in, and the fifth time somebody
 *  sees it during an incident it must still not be in their way. */
export const SUCCESS_MS = 900

const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
const smooth = (x: number) => {
  const t = clamp01(x)
  return t * t * (3 - 2 * t)
}

/** A refusal: up in 80 ms, gone by 900 ms. */
export function errorFlash(elapsed: number): number {
  if (elapsed <= 0 || elapsed >= 0.9) return 0
  if (elapsed < 0.08) return smooth(elapsed / 0.08)
  return 1 - smooth((elapsed - 0.08) / 0.82)
}

/** A keystroke's arc of light: bright at once, fading over 600 ms. Driven by
 *  the key event, never the value, so it tells an onlooker nothing the
 *  password field's own dots do not. */
export function pulseGlow(elapsed: number): number {
  if (elapsed < 0 || elapsed >= 0.6) return 0
  return 1 - smooth(elapsed / 0.6)
}

/** The success sequence: the diamond ring — one bead of sunlight at the limb —
 *  peaks early, then the sky goes dark so the console arrives out of black
 *  rather than cutting in over a busy frame. */
export function successCurve(elapsed: number): { ring: number; totality: number } {
  if (elapsed <= 0) return { ring: 0, totality: 0 }
  const end = SUCCESS_MS / 1000
  const ring = elapsed < 0.2 ? smooth(elapsed / 0.2) : 1 - smooth((elapsed - 0.2) / 0.45)
  const totality = smooth((elapsed - 0.3) / (end - 0.3))
  return { ring, totality }
}
