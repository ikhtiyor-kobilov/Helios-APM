/*
 * What the service graph behind the login form is doing, as numbers.
 *
 * Kept apart from the WebGL code on purpose: this is the part with decisions
 * in it — how fast, how bright, how long — and it is the part a test can
 * reach. jsdom has no WebGL, so everything that can be said without a GPU is
 * said here. The failure envelope is needed per vertex, so it is also written
 * out as GLSL (FAIL_GLSL) from the same constants; the test pins the two to
 * each other through those constants and the shape of the curve.
 *
 * Two kinds of change are modelled differently:
 *
 *  - a phase is a *mood* the graph eases towards and stays in (idle, typing,
 *    waiting on the server). Eased, because a snap from one speed to another
 *    reads as a dropped frame rather than a reaction.
 *  - a failure and a success are *events* with a fixed shape in
 *    time, started when they happen and finished whatever the phase does next.
 */

export type GraphPhase = 'idle' | 'focus' | 'submitting' | 'error' | 'success'

export interface Mood {
  /** Traffic speed, as a multiple of the resting rate. */
  speed: number
  /** How bright everything burns. */
  glow: number
  /** How bright the golden routes burn, on top of their own swell. */
  gold: number
}

const MOODS: Record<GraphPhase, Mood> = {
  idle: { speed: 1, glow: 1, gold: 0 },
  // Somebody is typing: the graph stops competing for their eyes — slower and
  // a little dimmer, never stopped, so it is still plainly alive.
  focus: { speed: 0.6, glow: 0.8, gold: 0 },
  // The request is in flight: traffic quickens and the golden routes light,
  // which is the sign-in's own request crossing the system.
  submitting: { speed: 2.4, glow: 1.1, gold: 0.7 },
  // The refusal plays as a failure at the auth service; the mood itself is
  // back to typing, because typing is what happens next.
  error: { speed: 0.6, glow: 0.8, gold: 0 },
  success: { speed: 3, glow: 1.2, gold: 1 },
}

export function moodFor(phase: GraphPhase): Mood {
  return MOODS[phase]
}

/** Time constant of the easing between moods, in seconds. */
const MOOD_TAU = 0.45

/** Fraction of the way to a target one frame of exponential easing covers.
 *  Frame-rate independent, and never past 1 however long the frame was —
 *  which matters when a backgrounded tab comes back with a long delta. */
export function ease(dt: number, tau: number): number {
  return 1 - Math.exp(-Math.max(0, dt) / tau)
}

export function approach(current: Mood, target: Mood, dt: number): Mood {
  const k = ease(dt, MOOD_TAU)
  return {
    speed: current.speed + (target.speed - current.speed) * k,
    glow: current.glow + (target.glow - current.glow) * k,
    gold: current.gold + (target.gold - current.gold) * k,
  }
}

const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
/** GLSL's smoothstep, edge0 < edge1 only (the reverse is undefined in GLSL,
 *  and this mirrors it). */
const smoothstep = (e0: number, e1: number, x: number) => {
  const t = clamp01((x - e0) / (e1 - e0))
  return t * t * (3 - 2 * t)
}

/* --- failure ---------------------------------------------------------------
 * A failure at one node: it flashes red and a ring leaves it; after a beat a
 * red wave runs back along the edges to its callers, hop by hop, and each
 * warms as the wave arrives, holds, and cools. The origin holds longest —
 * it is the cause; the rest are symptoms, and dimmer. */

export const FAIL = {
  /** Seconds between the origin's flash and the first wave leaving it. */
  lead: 0.55,
  /** Seconds the wave takes to cross one edge. */
  hop: 0.8,
  attack: 0.18,
  holdOrigin: 2.6,
  holdDependent: 1.1,
  release: 1.8,
  /** How red a dependent gets, the origin being 1. */
  dependentPeak: 0.62,
} as const

/** When the wave reaches a node `hop` steps from the origin. */
export function arrival(hop: number): number {
  return hop <= 0 ? 0 : FAIL.lead + hop * FAIL.hop
}

/** How red a node `hop` steps from the failure is, `t` seconds into it.
 *  -1 is a node the failure does not reach. */
export function redness(hop: number, t: number): number {
  if (hop < 0) return 0
  const origin = hop === 0
  const hold = origin ? FAIL.holdOrigin : FAIL.holdDependent
  const dt = t - arrival(hop)
  const rise = smoothstep(0, FAIL.attack, dt)
  const fall = 1 - smoothstep(FAIL.attack + hold, FAIL.attack + hold + FAIL.release, dt)
  return (origin ? 1 : FAIL.dependentPeak) * rise * fall
}

/** How long a failure of `depth` hops plays, end to end. */
export function failureLength(depth: number): number {
  const origin = FAIL.attack + FAIL.holdOrigin + FAIL.release
  const last = arrival(depth) + FAIL.attack + FAIL.holdDependent + FAIL.release
  return Math.max(origin, last)
}

/** The calm between two failures: long enough that the graph is mostly seen
 *  healthy, varied so it never becomes a metronome. */
export function calmAfter(random: () => number): number {
  return 4 + random() * 5
}

/** The same envelope for the shaders. `uFailT` is seconds into the current
 *  failure; a large negative number when none is playing. */
export const FAIL_GLSL = /* glsl */ `
uniform float uFailT;
float failArrival(float hop) { return hop < 0.5 ? 0.0 : ${FAIL.lead.toFixed(4)} + hop * ${FAIL.hop.toFixed(4)}; }
float failRed(float hop) {
  if (hop < -0.5) return 0.0;
  bool origin = hop < 0.5;
  float hold = origin ? ${FAIL.holdOrigin.toFixed(4)} : ${FAIL.holdDependent.toFixed(4)};
  float dt = uFailT - failArrival(hop);
  float rise = smoothstep(0.0, ${FAIL.attack.toFixed(4)}, dt);
  float fall = 1.0 - smoothstep(${FAIL.attack.toFixed(4)} + hold, ${FAIL.attack.toFixed(4)} + hold + ${FAIL.release.toFixed(4)}, dt);
  return (origin ? 1.0 : ${FAIL.dependentPeak.toFixed(4)}) * rise * fall;
}
`

/** The ring that leaves a failing node: radius 0..1 of its sprite and
 *  brightness, over 1.6 s. Ease-out, so it slows as it spreads, as a
 *  pressure wave does. */
export function ring(t: number): { radius: number; glow: number } {
  if (t < 0 || t >= 1.6) return { radius: 0, glow: 0 }
  const k = t / 1.6
  return { radius: 0.08 + 0.92 * (1 - Math.pow(1 - k, 3)), glow: smoothstep(0, 0.06, t) * (1 - smoothstep(0.2, 1, k)) }
}

/* --- golden routes ---------------------------------------------------------- */

/** How bright golden route `i` is at `t`: a steady glow, and every so often
 *  a swell as if a traced request were crossing it. The periods differ per
 *  route so the swells never line up into one beat. */
export function routeSwell(t: number, i: number): number {
  const period = 13 + i * 4.7
  const phase = (t + i * 5.3) / period
  const x = phase - Math.floor(phase)
  // A 3-second bump in each period; zero the rest of the time.
  const bump = x < 0.25 ? Math.sin((x / 0.25) * Math.PI) : 0
  return 0.42 + 0.58 * bump * bump
}

/* --- success --------------------------------------------------------------- */

/** How long the success sequence runs before the console is navigated to.
 *  About a second: it plays on every sign-in, and the fifth time somebody
 *  sees it during an incident it must still not be in their way. */
export const SUCCESS_MS = 1050

/** The success sequence: the golden routes flood the graph, then the whole
 *  picture fades so the console arrives out of the dark rather than cutting
 *  in over a moving picture. */
export function successCurve(elapsed: number): { flood: number; fade: number } {
  // Not started is "since forever" to the scene (successAt = -Infinity), and
  // must read as nothing at all — not as a sequence long finished, which is a
  // screen faded to black.
  if (!(elapsed > 0) || !Number.isFinite(elapsed)) return { flood: 0, fade: 0 }
  const end = SUCCESS_MS / 1000
  return { flood: smoothstep(0, end * 0.45, elapsed), fade: smoothstep(end * 0.55, end, elapsed) }
}

/* --- quality ---------------------------------------------------------------- */

export interface Quality {
  services: number
  instances: number
  externals: number
  /** Particles per unit of edge weight. */
  traffic: number
  dust: number
  maxDpr: number
}

/**
 * How much graph a device gets, or null for the CSS picture instead.
 *
 * Decided by what the browser says about itself before anything is drawn —
 * a phone-width screen gets a sparser graph because it shows less of it and
 * has less to draw it with; a machine reporting two cores or two gigabytes
 * gets no WebGL at all. The scene also watches its own frame time and steps
 * down from there.
 */
export function qualityFor(width: number, cores: number | undefined, memoryGb: number | undefined): Quality | null {
  if ((cores !== undefined && cores <= 2) || (memoryGb !== undefined && memoryGb <= 2)) return null
  if (width < 640) return { services: 3, instances: 1, externals: 4, traffic: 1.6, dust: 140, maxDpr: 1.5 }
  if (width < 1024) return { services: 5, instances: 2, externals: 6, traffic: 2.4, dust: 260, maxDpr: 1.5 }
  return { services: 7, instances: 3, externals: 8, traffic: 3.4, dust: 420, maxDpr: 1.75 }
}
