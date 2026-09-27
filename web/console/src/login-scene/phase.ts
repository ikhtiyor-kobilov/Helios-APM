/*
 * What the sun behind the login form is doing, as numbers.
 *
 * Kept apart from the three.js scene on purpose: this is the part with
 * decisions in it — how fast, how bright, how long — and it is the part a
 * test can reach. jsdom has no WebGL, so everything that can be said without
 * a GPU is said here and the scene only copies these values into uniforms.
 *
 * Two kinds of change are modelled differently:
 *
 *  - a phase is a *mood* the sun eases towards and stays in (idle, typing,
 *    waiting on the server). Eased, because a snap from one convection speed
 *    to another reads as a glitch rather than a reaction.
 *  - the sunrise, a refusal, a keystroke and a success are *events* with a
 *    fixed shape in time, started when they happen and finished whatever the
 *    phase does next. An error that stayed red for as long as the message
 *    stayed on screen would be scolding somebody who is already retyping.
 */

export type SolarPhase = 'idle' | 'focus' | 'submitting' | 'error' | 'success'

export interface Mood {
  /** How fast the granulation churns, as a multiple of the resting rate. */
  boil: number
  /** How bright and how tall the coronal loops stand. */
  activity: number
  /** Overall brightness of the surface and its glow. */
  heat: number
  /** How far the corona's glow reaches past the limb. */
  reach: number
}

const MOODS: Record<SolarPhase, Mood> = {
  idle: { boil: 1, activity: 1, heat: 1, reach: 1 },
  // Somebody is typing: the page should stop competing for their eyes.
  focus: { boil: 0.6, activity: 0.75, heat: 0.92, reach: 0.9 },
  // The request is in flight: the surface churns and the loops draw tight
  // and bright, the way an active region looks just before it lets go.
  submitting: { boil: 2.6, activity: 1.6, heat: 1.12, reach: 1.15 },
  // The tint carries the refusal (errorTint); the mood is back to typing,
  // because typing is what happens next.
  error: { boil: 0.6, activity: 0.75, heat: 0.92, reach: 0.9 },
  // The dive takes over during success; the mood only has to not fight it.
  success: { boil: 3, activity: 1.8, heat: 1.25, reach: 1.2 },
}

export function moodFor(phase: SolarPhase): Mood {
  return MOODS[phase]
}

/** Time constant of the easing between moods, in seconds. Slower than a
 *  button's hover: this is a star, and it should feel heavy. */
const MOOD_TAU = 0.6

/** One frame of exponential easing towards `target`. Frame-rate independent,
 *  and it cannot overshoot however long the frame was — which matters when a
 *  backgrounded tab comes back with a multi-second delta. */
export function approach(current: Mood, target: Mood, dt: number): Mood {
  const k = 1 - Math.exp(-Math.max(0, dt) / MOOD_TAU)
  return {
    boil: current.boil + (target.boil - current.boil) * k,
    activity: current.activity + (target.activity - current.activity) * k,
    heat: current.heat + (target.heat - current.heat) * k,
    reach: current.reach + (target.reach - current.reach) * k,
  }
}

/** How long the success sequence runs before the console is navigated to.
 *  Under a second: this plays on every sign-in, and the fifth time somebody
 *  sees it during an incident it must still not be in their way. */
export const SUCCESS_MS = 900

/** How long the sunrise takes when the page opens. */
export const RISE_S = 1.8

const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
const smooth = (x: number) => {
  const t = clamp01(x)
  return t * t * (3 - 2 * t)
}

/** The sunrise: the limb slides in from past the edge and brightens out of
 *  black. Ease-out — fast at first and settling — because a sunrise that
 *  accelerated into place would land with a bump. */
export function riseCurve(elapsed: number): number {
  const t = clamp01(elapsed / RISE_S)
  return 1 - Math.pow(1 - t, 3)
}

/** A refusal: the surface reddens in 150 ms and cools over the next second
 *  and a half. No shake, no flash — the message says what happened; the sun
 *  only agrees with it. */
export function errorTint(elapsed: number): number {
  if (elapsed <= 0 || elapsed >= 1.7) return 0
  if (elapsed < 0.15) return smooth(elapsed / 0.15)
  return 1 - smooth((elapsed - 0.15) / 1.55)
}

/** A keystroke's flare: a small jet lifts off the limb and falls back over
 *  900 ms. Driven by the key event, never the value, so it tells an onlooker
 *  nothing the password field's own dots do not. */
export function flareCurve(elapsed: number): { lift: number; glow: number } {
  if (elapsed < 0 || elapsed >= 0.9) return { lift: 0, glow: 0 }
  const lift = 1 - Math.pow(1 - clamp01(elapsed / 0.6), 2)
  const glow = elapsed < 0.06 ? smooth(elapsed / 0.06) : 1 - smooth((elapsed - 0.06) / 0.84)
  return { lift, glow }
}

/** The success sequence: the camera falls towards the surface — slowly, then
 *  all at once — and the last fifth goes dark, so the console arrives out of
 *  black rather than cutting in over a screen full of fire. */
export function successCurve(elapsed: number): { dive: number; dark: number } {
  if (elapsed <= 0) return { dive: 0, dark: 0 }
  const end = SUCCESS_MS / 1000
  const d = clamp01(elapsed / (end * 0.85))
  const dive = d * d * d
  const dark = smooth((elapsed - end * 0.62) / (end * 0.38))
  return { dive, dark }
}
