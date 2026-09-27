/*
 * The three.js side of the login sun: a renderer, one draw call and a frame
 * loop.
 *
 * This module is only ever reached through `import()` from SolarBackdrop, so
 * three.js is its own chunk and the console's entry bundle — which the login
 * screen is part of — does not grow by a byte for it. It knows nothing about
 * React; the component drives it through the handful of methods on
 * SolarScene.
 *
 * All the decisions about timing and intensity live in phase.ts, and where
 * things stand in geometry.ts. This file copies them into uniforms.
 */

import {
  BufferAttribute,
  BufferGeometry,
  Camera,
  Mesh,
  RawShaderMaterial,
  Scene,
  Vector2,
  Vector3,
  Vector4,
  WebGLRenderer,
} from 'three'

import { coronalLoop, LOOP_SLOTS, sunFor, visibleLimb, type Sun } from './geometry'
import type { SolarPalette } from './palette'
import {
  approach,
  errorTint,
  flareCurve,
  moodFor,
  riseCurve,
  successCurve,
  type Mood,
  type SolarPhase,
} from './phase'
import { SUN_FRAGMENT, SUN_VERTEX } from './shaders'

export interface SolarScene {
  setPhase(phase: SolarPhase): void
  /** One keystroke. */
  pulse(): void
  /** Pointer position, -1..1 on each axis from the viewport's centre. */
  setPointer(x: number, y: number): void
  dispose(): void
}

export interface SceneOptions {
  /** False under prefers-reduced-motion: one frame is drawn, and redrawn only
   *  when the layout changes. The picture stays; the motion goes. */
  animate: boolean
  /** The GPU took the context away. The component falls back to the CSS sun
   *  rather than leaving a black rectangle. */
  onLost: () => void
}

/** Device pixels are capped: the granulation is the finest thing drawn and it
 *  is still several pixels across, while the shader's cost is per pixel —
 *  and this one runs cellular noise over half the screen. */
const MAX_DPR = 1.5
const MAX_PIXELS = 2_800_000

const FLARE_SLOTS = 4
/** Successive keystrokes land a golden ratio apart along the visible limb,
 *  so a burst of typing spreads along the horizon instead of stacking. */
const GOLDEN = 0.618034

export function createSolarScene(
  canvas: HTMLCanvasElement,
  palette: SolarPalette,
  options: SceneOptions,
): SolarScene {
  const renderer = new WebGLRenderer({
    canvas,
    antialias: false,
    alpha: false,
    depth: false,
    stencil: false,
    // Not low-power: on a laptop with two GPUs the integrated one cannot
    // hold 60 fps under this shader, and the page is only open for seconds.
    powerPreference: 'default',
  })
  renderer.setClearColor(0x000000, 1)

  const scene = new Scene()
  // The vertex shader writes clip space itself; the camera is there because
  // render() insists on one.
  const camera = new Camera()

  const colour = (rgb: [number, number, number]) => new Vector3(...rgb)
  const material = new RawShaderMaterial({
    vertexShader: SUN_VERTEX,
    fragmentShader: SUN_FRAGMENT,
    depthTest: false,
    depthWrite: false,
    uniforms: {
      u_res: { value: new Vector2(1, 1) },
      u_dpr: { value: 1 },
      u_sun: { value: new Vector3(0, 0, 1) },
      u_starShift: { value: new Vector2(0, 0) },
      u_time: { value: 0 },
      u_boil: { value: 0 },
      u_heat: { value: 1 },
      u_reach: { value: 1 },
      u_activity: { value: 1 },
      u_error: { value: 0 },
      u_rise: { value: 0 },
      u_dark: { value: 0 },
      u_loops: { value: Array.from({ length: LOOP_SLOTS }, () => new Vector4()) },
      u_flares: { value: Array.from({ length: FLARE_SLOTS }, () => new Vector4()) },
      c_void: { value: colour(palette.void) },
      c_sky: { value: colour(palette.sky) },
      c_core: { value: colour(palette.core) },
      c_inner: { value: colour(palette.inner) },
      c_surface: { value: colour(palette.surface) },
      c_deep: { value: colour(palette.deep) },
      c_limb: { value: colour(palette.limb) },
      c_star: { value: colour(palette.star) },
      c_error: { value: colour(palette.error) },
    },
  })
  const geometry = new BufferGeometry()
  geometry.setAttribute(
    'position',
    new BufferAttribute(new Float32Array([-1, -1, 0, 3, -1, 0, -1, 3, 0]), 3),
  )
  const mesh = new Mesh(geometry, material)
  mesh.frustumCulled = false
  scene.add(mesh)
  const u = material.uniforms

  let cssWidth = 1
  let cssHeight = 1
  let dpr = 1
  let sun: Sun = sunFor(1, 1)
  let arc: [number, number] = [Math.PI * 0.8, Math.PI * 1.2]
  function resize() {
    cssWidth = Math.max(1, canvas.clientWidth)
    cssHeight = Math.max(1, canvas.clientHeight)
    dpr = Math.min(window.devicePixelRatio || 1, MAX_DPR)
    const area = cssWidth * cssHeight * dpr * dpr
    if (area > MAX_PIXELS) dpr *= Math.sqrt(MAX_PIXELS / area)
    renderer.setPixelRatio(dpr)
    renderer.setSize(cssWidth, cssHeight, false)
    u.u_res.value.set(cssWidth * dpr, cssHeight * dpr)
    u.u_dpr.value = dpr
    sun = sunFor(cssWidth, cssHeight)
    arc = visibleLimb(sun, cssWidth, cssHeight)
  }

  // --- state -------------------------------------------------------------

  const now = () => performance.now() / 1000
  let phase: SolarPhase = 'idle'
  let mood: Mood = { ...moodFor('idle') }
  let boil = 0
  // null until it happens. Not -Infinity: "infinitely long ago" is a
  // finished success sequence, which is a black screen.
  let errorAt: number | null = null
  let successAt: number | null = null
  let flares: { at: number; along: number }[] = []
  let flareCount = 0
  const pointer = { x: 0, y: 0 }
  const pointerTarget = { x: 0, y: 0 }

  function frame(dt: number, t: number) {
    mood = approach(mood, moodFor(phase), dt)
    boil += dt * mood.boil

    const kp = 1 - Math.exp(-dt / 0.9)
    pointer.x += (pointerTarget.x - pointer.x) * kp
    pointer.y += (pointerTarget.y - pointer.y) * kp

    const rise = options.animate ? riseCurve(t) : 1
    const success = successAt === null ? { dive: 0, dark: 0 } : successCurve(t - successAt)

    // Where the limb faces the page: the middle of the visible arc. The
    // sunrise slides the sun in along this direction from past the edge; the
    // dive zooms about a point inside the limb here — deep enough that the
    // limb has left the screen by the end, so the last thing seen is surface,
    // shallow enough that a loop sweeps past on the way in.
    const facing = (arc[0] + arc[1]) / 2
    const out = { x: -Math.cos(facing), y: Math.sin(facing) } // CSS, y down, away from the page
    let cx = sun.x + out.x * sun.r * 0.22 * (1 - rise)
    let cy = sun.y + out.y * sun.r * 0.22 * (1 - rise)
    let r = sun.r
    // The sun sits a little against the pointer, the stars less: two planes
    // of depth from one mouse, and neither moves enough to chase.
    cx -= pointer.x * r * 0.018
    cy -= pointer.y * r * 0.018
    if (success.dive > 0) {
      const fx = cx - out.x * r * 0.86
      const fy = cy - out.y * r * 0.86
      const zoom = 1 + success.dive * 9
      cx = fx + (cx - fx) * zoom
      cy = fy + (cy - fy) * zoom
      r *= zoom
    }
    // GL's origin is bottom-left; the DOM's is top-left.
    u.u_sun.value.set(cx * dpr, (cssHeight - cy) * dpr, r * dpr)
    u.u_starShift.value.set(pointer.x * 6, -pointer.y * 6)

    u.u_time.value = t
    u.u_boil.value = boil
    u.u_heat.value = mood.heat
    u.u_reach.value = mood.reach
    u.u_activity.value = mood.activity
    u.u_error.value = errorAt === null ? 0 : errorTint(t - errorAt)
    u.u_rise.value = rise
    u.u_dark.value = success.dark

    const loops = u.u_loops.value as Vector4[]
    loops.forEach((slot, i) => {
      const loop = coronalLoop(i, t, arc)
      slot.set(
        loop.angle,
        loop.halfWidth,
        loop.height * (0.85 + 0.15 * mood.activity),
        loop.glow * Math.min(1.5, mood.activity),
      )
    })

    flares = flares.filter((f) => t - f.at < 0.9)
    const slots = u.u_flares.value as Vector4[]
    slots.forEach((slot, i) => {
      const f = flares[i]
      if (!f) {
        slot.set(0, 0, 0, 0)
        return
      }
      const { lift, glow } = flareCurve(t - f.at)
      slot.set(arc[0] + f.along * (arc[1] - arc[0]), lift, glow, f.along * 97)
    })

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
    // fast-forward a minute of convection in one frame.
    const dt = Math.min(0.1, t - last)
    last = t
    frame(dt, t - startedAt)
  }
  /** Without motion there is no loop; a single frame is drawn whenever the
   *  picture would otherwise be out of date. The moods are applied at once,
   *  and the moment is a fixed one with a loop standing. */
  function still() {
    mood = { ...moodFor(phase) }
    frame(0, 6)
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
      const along = 0.12 + ((flareCount++ * GOLDEN) % 1) * 0.76
      flares = [...flares, { at: t, along }].slice(-FLARE_SLOTS)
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
      geometry.dispose()
      material.dispose()
      renderer.dispose()
    },
  }
}
