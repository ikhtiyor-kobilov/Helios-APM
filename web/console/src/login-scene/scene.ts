/*
 * The three.js side of the login eclipse: a renderer, two draw calls and a
 * frame loop.
 *
 * This module is only ever reached through `import()` from
 * EclipseBackdrop, so three.js is its own chunk and the console's entry
 * bundle — which the login screen is part of — does not grow by a byte for
 * it. It knows nothing about React; the component drives it through the
 * handful of methods on EclipseScene.
 *
 * All the decisions about timing and intensity live in phase.ts. This file
 * copies them into uniforms.
 */

import {
  AdditiveBlending,
  BufferAttribute,
  BufferGeometry,
  Camera,
  Mesh,
  Points,
  RawShaderMaterial,
  Scene,
  Vector2,
  Vector3,
  WebGLRenderer,
} from 'three'

import type { EclipsePalette } from './palette'
import {
  approach,
  errorFlash,
  moodFor,
  pulseGlow,
  successCurve,
  type EclipsePhase,
  type Mood,
} from './phase'
import { CORONA_FRAGMENT, CORONA_VERTEX, SPAN_FRAGMENT, SPAN_VERTEX } from './shaders'

/** Where the moon sits, in CSS pixels from the viewport's top-left. */
export interface Moon {
  x: number
  y: number
  r: number
}

export interface EclipseScene {
  setPhase(phase: EclipsePhase): void
  /** One keystroke. */
  pulse(): void
  setMoon(moon: Moon): void
  /** Pointer position, -1..1 on each axis from the viewport's centre. */
  setPointer(x: number, y: number): void
  dispose(): void
}

export interface SceneOptions {
  /** False under prefers-reduced-motion: one frame is drawn, and redrawn only
   *  when the layout changes. The picture stays; the motion goes. */
  animate: boolean
  /** The GPU took the context away. The component falls back to the CSS
   *  corona rather than leaving a black rectangle. */
  onLost: () => void
}

/** Device pixels are capped: the corona is soft by nature and gains nothing
 *  from a 3x panel, while the fragment shader's cost is per pixel. */
const MAX_DPR = 1.75
const MAX_PIXELS = 3_600_000

/** Where on the limb the diamond ring appears: upper right, where the eye
 *  lands after the button. */
const RING_ANGLE = Math.PI * 0.22

/** Spans per 1080p screen; scaled with the viewport's area. Five spans a
 *  trace. */
const SPANS_PER_TRACE = 5
const TRACES_AT_1080P = 360

const PULSE_SLOTS = 4
/** Radians per second an arc runs along the limb. */
const PULSE_SPEED = 2.2
/** Successive keystrokes start their arc a golden angle apart, so a burst of
 *  typing spreads round the whole ring instead of stacking in one place. */
const GOLDEN_ANGLE = 2.399963

export function createEclipseScene(
  canvas: HTMLCanvasElement,
  palette: EclipsePalette,
  options: SceneOptions,
): EclipseScene {
  const renderer = new WebGLRenderer({
    canvas,
    antialias: false,
    alpha: false,
    depth: false,
    stencil: false,
    powerPreference: 'low-power',
  })
  renderer.setClearColor(0x000000, 1)
  renderer.autoClear = true

  const scene = new Scene()
  // The vertex shaders write clip space themselves; the camera is there
  // because render() insists on one.
  const camera = new Camera()

  const colour = (rgb: [number, number, number]) => new Vector3(...rgb)
  const shared = {
    u_res: { value: new Vector2(1, 1) },
    u_dpr: { value: 1 },
    u_moon: { value: new Vector3(0, 0, 1) },
    u_sun: { value: new Vector2(0, 0) },
    u_flow: { value: 0 },
    u_total: { value: 0 },
  }

  const coronaMaterial = new RawShaderMaterial({
    vertexShader: CORONA_VERTEX,
    fragmentShader: CORONA_FRAGMENT,
    depthTest: false,
    depthWrite: false,
    uniforms: {
      ...shared,
      u_time: { value: 0 },
      u_reach: { value: 1 },
      u_heat: { value: 1 },
      u_breath: { value: 1 },
      u_error: { value: 0 },
      u_errorAge: { value: 99 },
      u_pulses: { value: Array.from({ length: PULSE_SLOTS }, () => new Vector2(0, 0)) },
      u_ringAngle: { value: RING_ANGLE },
      u_ring: { value: 0 },
      c_void: { value: colour(palette.void) },
      c_sky: { value: colour(palette.sky) },
      c_core: { value: colour(palette.core) },
      c_inner: { value: colour(palette.inner) },
      c_corona: { value: colour(palette.corona) },
      c_outer: { value: colour(palette.outer) },
      c_star: { value: colour(palette.star) },
      c_error: { value: colour(palette.error) },
    },
  })
  const coronaGeometry = new BufferGeometry()
  coronaGeometry.setAttribute(
    'position',
    new BufferAttribute(new Float32Array([-1, -1, 0, 3, -1, 0, -1, 3, 0]), 3),
  )
  const corona = new Mesh(coronaGeometry, coronaMaterial)
  corona.frustumCulled = false
  corona.renderOrder = 0
  scene.add(corona)

  const spanMaterial = new RawShaderMaterial({
    vertexShader: SPAN_VERTEX,
    fragmentShader: SPAN_FRAGMENT,
    transparent: true,
    blending: AdditiveBlending,
    depthTest: false,
    depthWrite: false,
    uniforms: {
      ...shared,
      c_span: { value: colour(palette.span) },
      c_core: { value: colour(palette.core) },
    },
  })
  let spanGeometry = new BufferGeometry()
  const spans = new Points(spanGeometry, spanMaterial)
  spans.frustumCulled = false
  spans.renderOrder = 1
  scene.add(spans)

  /* Spans are seeded per viewport size: a phone needs a fraction of what a
     wide monitor does, and a fixed count either crowds one or starves the
     other. Seeded deterministically, so a resize does not reshuffle the sky. */
  let seededFor = 0
  function seedSpans(cssWidth: number, cssHeight: number) {
    const traces = Math.round(
      Math.min(2.2, Math.max(0.35, (cssWidth * cssHeight) / (1920 * 1080))) * TRACES_AT_1080P,
    )
    if (traces === seededFor) return
    seededFor = traces
    const count = traces * SPANS_PER_TRACE
    const seed = new Float32Array(count * 4)
    const size = new Float32Array(count)
    let s = 0x9e3779b9
    const rand = () => {
      // xorshift32: small, fast, and the same sky every time.
      s ^= s << 13
      s ^= s >>> 17
      s ^= s << 5
      return (s >>> 0) / 4294967296
    }
    for (let t = 0; t < traces; t++) {
      const angle = rand() * Math.PI * 2
      const orbit = 1.5 + rand() * 3
      const speed = 0.55 + rand() * 0.9
      const phase = rand()
      for (let k = 0; k < SPANS_PER_TRACE; k++) {
        const i = t * SPANS_PER_TRACE + k
        seed.set([angle, orbit, speed, (phase + k * 0.012) % 1], i * 4)
        // The root span leads and is the largest; children trail smaller.
        size[i] = k === 0 ? 5 + rand() * 2 : 3 + rand() * 1.5
      }
    }
    const next = new BufferGeometry()
    next.setAttribute('position', new BufferAttribute(new Float32Array(count * 3), 3))
    next.setAttribute('a_seed', new BufferAttribute(seed, 4))
    next.setAttribute('a_size', new BufferAttribute(size, 1))
    spanGeometry.dispose()
    spanGeometry = next
    spans.geometry = next
  }

  let cssWidth = 1
  let cssHeight = 1
  let dpr = 1
  function resize() {
    cssWidth = Math.max(1, canvas.clientWidth)
    cssHeight = Math.max(1, canvas.clientHeight)
    dpr = Math.min(window.devicePixelRatio || 1, MAX_DPR)
    const area = cssWidth * cssHeight * dpr * dpr
    if (area > MAX_PIXELS) dpr *= Math.sqrt(MAX_PIXELS / area)
    renderer.setPixelRatio(dpr)
    renderer.setSize(cssWidth, cssHeight, false)
    shared.u_res.value.set(cssWidth * dpr, cssHeight * dpr)
    shared.u_dpr.value = dpr
    seedSpans(cssWidth, cssHeight)
  }

  // --- state -------------------------------------------------------------

  const now = () => performance.now() / 1000
  let phase: EclipsePhase = 'idle'
  let mood: Mood = { ...moodFor('idle') }
  let flow = 0
  // null until it happens. Not -Infinity: "infinitely long ago" is a
  // finished success sequence, which is a black screen.
  let errorAt: number | null = null
  let successAt: number | null = null
  let pulses: { angle: number; at: number }[] = []
  let pulseCount = 0
  // The moon is eased like everything else: the card grows when an error
  // message appears, and a moon that jumped with it would look broken.
  let moon: Moon | null = null
  let moonTarget: Moon | null = null
  const pointer = { x: 0, y: 0 }
  const pointerTarget = { x: 0, y: 0 }

  function frame(dt: number, t: number) {
    mood = approach(mood, moodFor(phase), dt)
    flow += dt * mood.flow

    if (moonTarget) {
      if (!moon) moon = { ...moonTarget }
      const k = 1 - Math.exp(-dt / 0.25)
      moon.x += (moonTarget.x - moon.x) * k
      moon.y += (moonTarget.y - moon.y) * k
      moon.r += (moonTarget.r - moon.r) * k
    }
    const kp = 1 - Math.exp(-dt / 0.6)
    pointer.x += (pointerTarget.x - pointer.x) * kp
    pointer.y += (pointerTarget.y - pointer.y) * kp

    const m = moon ?? { x: cssWidth / 2, y: cssHeight / 2, r: Math.min(cssWidth, cssHeight) * 0.3 }
    // GL's origin is bottom-left; the DOM's is top-left.
    const mx = m.x * dpr
    const my = (cssHeight - m.y) * dpr
    const mr = m.r * dpr
    shared.u_moon.value.set(mx, my, mr)
    // The sun drifts a little against the pointer, so the moon seems to slide
    // across it and the corona thickens on the side the pointer leaves.
    shared.u_sun.value.set(mx - pointer.x * mr * 0.035, my + pointer.y * mr * 0.035)
    shared.u_flow.value = flow

    const u = coronaMaterial.uniforms
    u.u_time.value = t
    u.u_reach.value = mood.reach
    u.u_heat.value = mood.heat
    u.u_breath.value = mood.breath
    u.u_errorAge.value = errorAt === null ? 99 : Math.min(99, t - errorAt)
    u.u_error.value = errorAt === null ? 0 : errorFlash(t - errorAt)

    pulses = pulses.filter((p) => t - p.at < 0.6)
    const slots = u.u_pulses.value as Vector2[]
    slots.forEach((slot, i) => {
      const p = pulses[i]
      if (p) slot.set(p.angle + (t - p.at) * PULSE_SPEED, pulseGlow(t - p.at))
      else slot.set(0, 0)
    })

    const success = successAt === null ? { ring: 0, totality: 0 } : successCurve(t - successAt)
    u.u_ring.value = success.ring
    shared.u_total.value = success.totality

    renderer.render(scene, camera)
  }

  // --- loop --------------------------------------------------------------

  let raf = 0
  let last = now()
  const startedAt = last
  function tick() {
    raf = requestAnimationFrame(tick)
    const t = now()
    // Capped: a tab that was hidden for a minute should resume, not
    // fast-forward a minute of flow in one frame.
    const dt = Math.min(0.1, t - last)
    last = t
    frame(dt, t - startedAt)
  }
  /** Without motion there is no loop; a single frame is drawn whenever the
   *  picture would otherwise be out of date. The moods are applied at once. */
  function still() {
    mood = { ...moodFor(phase) }
    if (moonTarget) moon = { ...moonTarget }
    frame(0, 12)
  }

  const onVisibility = () => {
    if (!options.animate) return
    cancelAnimationFrame(raf)
    if (!document.hidden) {
      last = now()
      raf = requestAnimationFrame(tick)
    }
  }
  const onLost = (event: Event) => {
    event.preventDefault()
    cancelAnimationFrame(raf)
    options.onLost()
  }
  const onResize = () => {
    resize()
    if (!options.animate) still()
  }

  canvas.addEventListener('webglcontextlost', onLost)
  window.addEventListener('resize', onResize)
  document.addEventListener('visibilitychange', onVisibility)

  resize()
  if (options.animate) raf = requestAnimationFrame(tick)
  else still()

  return {
    setPhase(next) {
      if (next === phase) return
      // Events are motion; a still frame shows the mood and nothing else.
      const t = now() - startedAt
      if (options.animate && next === 'error') errorAt = t
      if (options.animate && next === 'success') successAt = t
      phase = next
      if (!options.animate) still()
    },
    pulse() {
      if (!options.animate) return
      const t = now() - startedAt
      pulses = [...pulses, { angle: pulseCount++ * GOLDEN_ANGLE, at: t }].slice(-PULSE_SLOTS)
    },
    setMoon(next) {
      moonTarget = next
      if (!options.animate) still()
    },
    setPointer(x, y) {
      pointerTarget.x = x
      pointerTarget.y = y
    },
    dispose() {
      cancelAnimationFrame(raf)
      canvas.removeEventListener('webglcontextlost', onLost)
      window.removeEventListener('resize', onResize)
      document.removeEventListener('visibilitychange', onVisibility)
      coronaGeometry.dispose()
      coronaMaterial.dispose()
      spanGeometry.dispose()
      spanMaterial.dispose()
      renderer.dispose()
    },
  }
}
