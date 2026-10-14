import { useEffect, useRef } from 'react'

import { parseHex } from '../login-scene/palette'
import type { RGB } from '../login-scene/palette'

/*
 * The aurora behind every page.
 *
 * An animated full-screen shader used to cost a core on a modest laptop and
 * made every chart above it stutter (it was taken out for that). This one is
 * built around that budget rather than in spite of it:
 *
 *   - it is drawn at a fraction of the screen's resolution (SCALE) and
 *     stretched by the compositor. An aurora has no edges, so the bilinear
 *     upscale is invisible and a 1440p screen costs about 60 000 fragments;
 *   - it draws at most FPS frames a second, which is plenty for something that
 *     drifts across the sky over minutes;
 *   - it stops while the tab is hidden, and a reader who asked for reduced
 *     motion gets one still frame;
 *   - raw WebGL2, no three.js: the shell must not pull the map's renderer into
 *     the first bundle.
 *
 * Anything that goes wrong — no WebGL2, a missing token, a lost context — and
 * the canvas is simply removed: the still CSS gradient under it (.ambient) is
 * the fallback, and is the same palette.
 */

const SCALE = 0.28
const FPS = 30

const TOKENS = ['--bg-base', '--aurora-1', '--aurora-2', '--aurora-3', '--aurora-4'] as const

const VERTEX = `#version 300 es
in vec2 aPos;
void main() { gl_Position = vec4(aPos, 0.0, 1.0); }
`

const FRAGMENT = `#version 300 es
precision highp float;
uniform vec2 uRes;
uniform float uTime;
uniform vec2 uPointer;
uniform vec3 uBase;
uniform vec3 uC1;
uniform vec3 uC2;
uniform vec3 uC3;
uniform vec3 uC4;
out vec4 outColor;

float hash(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}
float noise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x),
             mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x), u.y);
}
float fbm(vec2 p) {
  float v = 0.0;
  float a = 0.5;
  mat2 r = mat2(0.8, -0.6, 0.6, 0.8);
  for (int i = 0; i < 5; i++) {
    v += a * noise(p);
    p = r * p * 2.02;
    a *= 0.5;
  }
  return v;
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float aspect = uRes.x / uRes.y;
  vec2 p = vec2(uv.x * aspect, uv.y);
  float t = uTime * 0.035;

  // A warp field, so the curtains fold rather than slide.
  vec2 q = vec2(fbm(p * 1.3 + vec2(t, -t * 0.6)), fbm(p * 1.3 + vec2(-t * 0.8, t * 0.4) + 3.1));
  float w = fbm(vec2(p.x * 1.6 + q.x * 1.4 + t * 1.5, p.y * 0.35 + q.y * 0.6));

  // The rays: fine vertical streaks, which is what makes a glow an aurora.
  float rays = smoothstep(0.28, 0.92, fbm(vec2(p.x * 7.0 + q.x * 3.0, t * 2.0)));

  // The main curtain, high on the screen, with its light rising above it.
  float y0 = 0.7 + 0.14 * sin(p.x * 1.4 + t * 6.0 + q.y * 3.0) + 0.1 * (w - 0.5);
  float d0 = uv.y - y0;
  float curtain = exp(-d0 * d0 * 34.0) * (0.5 + 0.7 * rays) + step(0.0, d0) * exp(-d0 * 4.0) * 0.28 * rays;

  // A fainter second band lower down, in the cooler hues.
  float y1 = 0.32 + 0.1 * sin(p.x * 1.1 - t * 4.0 + q.x * 2.5);
  float d1 = uv.y - y1;
  float band = exp(-d1 * d1 * 55.0) * (0.35 + 0.65 * rays);

  // Hue drifts along the curtain: violet, through cyan, to magenta.
  float h = fract(p.x * 0.16 + q.x * 0.35 + t * 0.5);
  vec3 warm = mix(uC1, uC2, smoothstep(0.0, 0.55, h));
  warm = mix(warm, uC3, smoothstep(0.55, 1.0, h) * 0.75);
  vec3 cool = mix(uC4, uC2, q.y);

  vec3 c = uBase + warm * curtain * 0.72 + cool * band * 0.34;

  // The pointer lifts the sky under it a little: the page answers the hand.
  float glow = exp(-length((uv - uPointer) * vec2(aspect, 1.0)) * 3.2) * 0.05;
  c += uC1 * glow;

  // Darker at the corners, so the eye rests in the middle.
  c *= 0.82 + 0.18 * smoothstep(1.15, 0.2, length(uv - 0.5));
  // Dither: a smooth gradient in 8 bits bands without it.
  c += (hash(gl_FragCoord.xy + fract(uTime)) - 0.5) / 255.0;
  outColor = vec4(c, 1.0);
}
`

function readPalette(): RGB[] | null {
  const style = getComputedStyle(document.documentElement)
  const out: RGB[] = []
  for (const token of TOKENS) {
    const rgb = parseHex(style.getPropertyValue(token))
    if (!rgb) return null
    out.push(rgb)
  }
  return out
}

function compile(gl: WebGL2RenderingContext, type: number, source: string): WebGLShader | null {
  const shader = gl.createShader(type)
  if (!shader) return null
  gl.shaderSource(shader, source)
  gl.compileShader(shader)
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    gl.deleteShader(shader)
    return null
  }
  return shader
}

export function AuroraField() {
  const ref = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const canvas = ref.current
    if (!canvas) return
    const fail = () => canvas.remove()

    const palette = readPalette()
    const gl = palette ? canvas.getContext('webgl2', { antialias: false, alpha: false, depth: false, stencil: false, powerPreference: 'low-power' }) : null
    if (!gl || !palette) {
      fail()
      return
    }
    const vs = compile(gl, gl.VERTEX_SHADER, VERTEX)
    const fs = compile(gl, gl.FRAGMENT_SHADER, FRAGMENT)
    const program = gl.createProgram()
    if (!vs || !fs || !program) {
      fail()
      return
    }
    gl.attachShader(program, vs)
    gl.attachShader(program, fs)
    gl.linkProgram(program)
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      fail()
      return
    }
    gl.useProgram(program)

    // One triangle that covers the screen.
    const buffer = gl.createBuffer()
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW)
    const position = gl.getAttribLocation(program, 'aPos')
    gl.enableVertexAttribArray(position)
    gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0)

    const u = (name: string) => gl.getUniformLocation(program, name)
    const uRes = u('uRes')
    const uTime = u('uTime')
    const uPointer = u('uPointer')
    ;['uBase', 'uC1', 'uC2', 'uC3', 'uC4'].forEach((name, i) => gl.uniform3fv(u(name), palette[i]!))

    const resize = () => {
      const width = Math.max(1, Math.round(window.innerWidth * SCALE))
      const height = Math.max(1, Math.round(window.innerHeight * SCALE))
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width
        canvas.height = height
      }
      gl.viewport(0, 0, width, height)
      gl.uniform2f(uRes, width, height)
    }
    resize()

    // The pointer is eased toward, not jumped to, so the glow trails the hand.
    const pointer = { x: 0.5, y: 0.6, tx: 0.5, ty: 0.6 }
    const onPointer = (event: PointerEvent) => {
      pointer.tx = event.clientX / window.innerWidth
      pointer.ty = 1 - event.clientY / window.innerHeight
    }

    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    // Seeded from the clock, so a reload does not start the sky from the same
    // frame every time.
    const epoch = performance.now() - (Date.now() % 600_000)
    let frame = 0
    let last = 0

    const draw = (now: number) => {
      pointer.x += (pointer.tx - pointer.x) * 0.05
      pointer.y += (pointer.ty - pointer.y) * 0.05
      gl.uniform1f(uTime, (now - epoch) / 1000)
      gl.uniform2f(uPointer, pointer.x, pointer.y)
      gl.drawArrays(gl.TRIANGLES, 0, 3)
    }
    const loop = (now: number) => {
      frame = requestAnimationFrame(loop)
      if (now - last < 1000 / FPS) return
      last = now
      draw(now)
    }
    const start = () => {
      cancelAnimationFrame(frame)
      frame = 0
      // Always one still frame, so the canvas is never the black of an
      // undrawn buffer (a tab opened in the background starts hidden); the
      // motion only while somebody can see it.
      draw(performance.now())
      if (!document.hidden && !reduced?.matches) frame = requestAnimationFrame(loop)
    }
    start()

    const onLost = (event: Event) => {
      event.preventDefault()
      cancelAnimationFrame(frame)
      fail()
    }
    window.addEventListener('resize', resize)
    window.addEventListener('pointermove', onPointer, { passive: true })
    document.addEventListener('visibilitychange', start)
    reduced?.addEventListener?.('change', start)
    canvas.addEventListener('webglcontextlost', onLost)
    canvas.classList.add('is-live')

    return () => {
      cancelAnimationFrame(frame)
      window.removeEventListener('resize', resize)
      window.removeEventListener('pointermove', onPointer)
      document.removeEventListener('visibilitychange', start)
      reduced?.removeEventListener?.('change', start)
      canvas.removeEventListener('webglcontextlost', onLost)
      gl.deleteBuffer(buffer)
      gl.deleteProgram(program)
      gl.deleteShader(vs)
      gl.deleteShader(fs)
    }
  }, [])

  return <canvas ref={ref} className="aurora" aria-hidden="true" />
}
