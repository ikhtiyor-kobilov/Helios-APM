/*
 * The WebGL2 side of the login tunnel: one program, one triangle, a frame
 * loop.
 *
 * Raw WebGL rather than three.js: the whole picture is one fragment shader,
 * and a scene graph, a camera and a material for one full-screen triangle
 * was 150 kB the login screen downloaded to draw it. This module is only
 * reached through `import()` from WarpBackdrop, so it is its own chunk all
 * the same.
 *
 * All the decisions about timing and intensity live in motion.ts. This file
 * copies them into uniforms.
 */

import {
  approach,
  errorTint,
  jumpCurve,
  moodFor,
  openCurve,
  pulseRing,
  type Mood,
  type WarpPhase,
} from './motion'
import type { WarpPalette } from './palette'
import { PULSE_SLOTS, WARP_FRAGMENT, WARP_VERTEX } from './shader'

export interface WarpScene {
  setPhase(phase: WarpPhase): void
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
  /** The GPU took the context away. The component falls back to the CSS
   *  tunnel rather than leaving a black rectangle. */
  onLost: () => void
}

/** Device pixels are capped: the finest thing drawn is a ring a few pixels
 *  wide, and the shader's cost is per pixel. */
const MAX_DPR = 1.5
const MAX_PIXELS = 2_400_000

/** How far the far end leans towards the pointer, in screen units. */
const LEAN = 0.16
/** Travel per second at speed 1, in tunnel depth units. */
const CRUISE = 1.35
/** Turn of the walls per second at twist 1, in radians. */
const SPIN = 0.07

function compile(gl: WebGL2RenderingContext, type: number, source: string): WebGLShader {
  const shader = gl.createShader(type)
  if (!shader) throw new Error('could not create a shader')
  gl.shaderSource(shader, source)
  gl.compileShader(shader)
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader)
    gl.deleteShader(shader)
    throw new Error(`warp shader: ${log ?? 'compile failed'}`)
  }
  return shader
}

export function createWarpScene(canvas: HTMLCanvasElement, palette: WarpPalette, options: SceneOptions): WarpScene {
  const gl = canvas.getContext('webgl2', { antialias: false, alpha: false, depth: false, powerPreference: 'low-power' })
  if (!gl) throw new Error('no WebGL2 context')

  const vs = compile(gl, gl.VERTEX_SHADER, WARP_VERTEX)
  const fs = compile(gl, gl.FRAGMENT_SHADER, WARP_FRAGMENT)
  const program = gl.createProgram()
  if (!program) throw new Error('could not create a program')
  gl.attachShader(program, vs)
  gl.attachShader(program, fs)
  gl.bindAttribLocation(program, 0, 'position')
  gl.linkProgram(program)
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    throw new Error(`warp program: ${gl.getProgramInfoLog(program) ?? 'link failed'}`)
  }
  gl.useProgram(program)

  // One triangle that covers the screen: no seam down a diagonal, and one
  // fewer vertex than a quad.
  const buffer = gl.createBuffer()
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW)
  gl.enableVertexAttribArray(0)
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0)

  const u = (name: string) => gl.getUniformLocation(program, name)
  const loc = {
    res: u('uRes'),
    time: u('uTime'),
    travel: u('uTravel'),
    spin: u('uSpin'),
    glow: u('uGlow'),
    open: u('uOpen'),
    error: u('uError'),
    stretch: u('uStretch'),
    flash: u('uFlash'),
    fade: u('uFade'),
    pointer: u('uPointer'),
    pulse: u('uPulse'),
  }
  const colours: [string, keyof WarpPalette][] = [
    ['cVoid', 'void'],
    ['cDeep', 'deep'],
    ['cCyan', 'cyan'],
    ['cViolet', 'violet'],
    ['cMagenta', 'magenta'],
    ['cGold', 'gold'],
    ['cCore', 'core'],
    ['cError', 'error'],
  ]
  for (const [name, role] of colours) gl.uniform3fv(u(name), palette[role])

  let phase: WarpPhase = 'idle'
  let mood: Mood = moodFor('idle')
  let travel = 0
  let spin = 0
  let pointer = { x: 0, y: 0 }
  let lean = { x: 0, y: 0 }
  const start = performance.now() / 1000
  let last = start
  let errorAt = -Infinity
  let successAt = -Infinity
  // Keystroke start times, oldest overwritten first.
  const pulses: number[] = Array(PULSE_SLOTS).fill(-Infinity)
  let nextPulse = 0
  const pulseData = new Float32Array(PULSE_SLOTS * 2)

  function resize() {
    const dpr = Math.min(window.devicePixelRatio || 1, MAX_DPR)
    let w = Math.max(1, Math.round(canvas.clientWidth * dpr))
    let h = Math.max(1, Math.round(canvas.clientHeight * dpr))
    const over = (w * h) / MAX_PIXELS
    if (over > 1) {
      w = Math.round(w / Math.sqrt(over))
      h = Math.round(h / Math.sqrt(over))
    }
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w
      canvas.height = h
    }
    gl!.viewport(0, 0, w, h)
    gl!.uniform2f(loc.res, w, h)
  }

  function draw(now: number) {
    const dt = Math.min(0.1, Math.max(0, now - last))
    last = now
    const t = now - start

    mood = approach(mood, moodFor(phase), dt)
    const jump = jumpCurve(now - successAt)
    // The jump multiplies the speed, so the stretch reads as acceleration.
    travel += dt * CRUISE * mood.speed * (1 + jump.stretch * 14)
    spin += dt * SPIN * mood.twist
    // The lean follows the pointer at a walk, never a snap.
    const k = 1 - Math.exp(-dt / 0.6)
    lean = { x: lean.x + (pointer.x * LEAN - lean.x) * k, y: lean.y + (pointer.y * LEAN - lean.y) * k }

    for (let i = 0; i < PULSE_SLOTS; i++) {
      const ring = pulseRing(now - pulses[i])
      pulseData[i * 2] = ring.radius
      pulseData[i * 2 + 1] = ring.glow
    }

    gl!.uniform1f(loc.time, t)
    gl!.uniform1f(loc.travel, travel)
    gl!.uniform1f(loc.spin, spin)
    gl!.uniform1f(loc.glow, mood.glow)
    gl!.uniform1f(loc.open, options.animate ? openCurve(t) : 1)
    gl!.uniform1f(loc.error, errorTint(now - errorAt))
    gl!.uniform1f(loc.stretch, jump.stretch)
    gl!.uniform1f(loc.flash, jump.flash)
    gl!.uniform1f(loc.fade, jump.fade)
    // Screen y grows downwards; the shader's grows up.
    gl!.uniform2f(loc.pointer, lean.x, -lean.y)
    gl!.uniform2fv(loc.pulse, pulseData)
    gl!.drawArrays(gl!.TRIANGLES, 0, 3)
  }

  let frame = 0
  let disposed = false
  const loop = () => {
    if (disposed) return
    draw(performance.now() / 1000)
    frame = requestAnimationFrame(loop)
  }

  const onResize = () => {
    resize()
    if (!options.animate) draw(performance.now() / 1000)
  }
  const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(onResize) : null
  observer?.observe(canvas)
  window.addEventListener('resize', onResize)

  const onLost = (event: Event) => {
    event.preventDefault()
    dispose()
    options.onLost()
  }
  canvas.addEventListener('webglcontextlost', onLost)

  resize()
  if (options.animate) loop()
  else draw(performance.now() / 1000)

  function dispose() {
    if (disposed) return
    disposed = true
    cancelAnimationFrame(frame)
    observer?.disconnect()
    window.removeEventListener('resize', onResize)
    canvas.removeEventListener('webglcontextlost', onLost)
    if (!gl!.isContextLost()) {
      gl!.deleteBuffer(buffer)
      gl!.deleteProgram(program)
      gl!.deleteShader(vs)
      gl!.deleteShader(fs)
    }
  }

  return {
    setPhase(next) {
      if (next === phase) return
      const now = performance.now() / 1000
      if (next === 'error') errorAt = now
      if (next === 'success') successAt = now
      phase = next
      if (!options.animate) draw(now)
    },
    pulse() {
      if (!options.animate) return
      pulses[nextPulse] = performance.now() / 1000
      nextPulse = (nextPulse + 1) % PULSE_SLOTS
    },
    setPointer(x, y) {
      pointer = { x, y }
    },
    dispose,
  }
}
