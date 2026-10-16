import { useEffect, useRef } from 'react'

import { parseHex } from '../login-scene/palette'
import type { RGB } from '../login-scene/palette'
import { useTheme } from './ThemeProvider'
import { skyBufferSize, skyHour, starField, sunElevation, sunPosition } from './skyclock'
import type { ThemeChoice } from './skyclock'

/*
 * The sky behind every page: the reader's own, at the reader's own hour.
 *
 * HELIOS is the sun, so the background is the sky it crosses — a pale blue
 * day with slow cloud, the sun standing where the clock puts it, a twilight
 * that reddens the horizon on the side it set, and a night of real stars.
 *
 * It replaced an aurora that looked like a grid of tiles. That one drew at a
 * fixed 28% of the screen, put a dither and streaks finer than one of its own
 * pixels into the image, and let the browser stretch the result. So this one
 * is three layers, each drawn at the resolution its detail actually has:
 *
 *   - the sky itself (WebGL): nothing in it finer than a cloud's edge, drawn
 *     at a fixed pixel budget (skyBufferSize) and stretched — a stretch is
 *     invisible on an image with no detail at the size of a pixel;
 *   - the stars (2D canvas): points are the one thing a stretch ruins, so they
 *     are drawn at the device's full resolution — once per resize, not per
 *     frame — and the bright ones twinkle by a CSS opacity animation the
 *     compositor runs without a line of script;
 *   - the grain: the dither that keeps a dark gradient from banding, as a
 *     still full-resolution texture rather than per-pixel noise in the
 *     stretched layer (which is what the tiles were).
 *
 * Budget: ~240 000 fragments of a short shader, twenty frames a second (the
 * clouds move a fraction of a pixel a frame), nothing while the tab is
 * hidden, one still frame under reduced motion. Anything that goes wrong — no
 * WebGL2, a missing token, a lost context — removes the sky, and the still
 * CSS gradient under it (.ambient) is the fallback.
 */

const FPS = 20

const TOKENS = [
  '--sky-night-zenith',
  '--sky-night-horizon',
  '--sky-day-zenith',
  '--sky-day-horizon',
  '--sky-twilight',
  '--sky-afterglow',
  '--sky-sunlight',
  '--sky-cloud',
] as const
const UNIFORMS = ['uNightZ', 'uNightH', 'uDayZ', 'uDayH', 'uTwilight', 'uAfterglow', 'uSunlight', 'uCloud'] as const

const VERTEX = `#version 300 es
in vec2 aPos;
void main() { gl_Position = vec4(aPos, 0.0, 1.0); }
`

const FRAGMENT = `#version 300 es
precision highp float;
uniform vec2 uRes;
uniform float uTime;
uniform vec2 uSun;
uniform float uElev;
uniform vec3 uNightZ;
uniform vec3 uNightH;
uniform vec3 uDayZ;
uniform vec3 uDayH;
uniform vec3 uTwilight;
uniform vec3 uAfterglow;
uniform vec3 uSunlight;
uniform vec3 uCloud;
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
// Four octaves and no more: the finest one is still several drawn pixels
// wide, which is what lets the stretch stay invisible.
float fbm(vec2 p) {
  float v = 0.0;
  float a = 0.5;
  mat2 r = mat2(0.8, -0.6, 0.6, 0.8);
  for (int i = 0; i < 4; i++) {
    v += a * noise(p);
    p = r * p * 2.03;
    a *= 0.5;
  }
  return v;
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float aspect = uRes.x / uRes.y;
  vec2 p = vec2(uv.x * aspect, uv.y);
  float e = uElev;

  // How much of the day there is, and how much twilight: the latter peaks
  // just after the sun is down, when the horizon is reddest.
  float day = smoothstep(-0.08, 0.3, e);
  float twi = exp(-pow((e + 0.05) / 0.16, 2.0));

  // The dome: horizon at the bottom of the screen, zenith at the top.
  float g = pow(uv.y, 0.85);
  vec3 c = mix(mix(uNightH, uNightZ, g), mix(uDayH, uDayZ, smoothstep(0.0, 1.0, g)), day);

  // Twilight: warm low on the side the sun is, violet higher up.
  vec2 sp = vec2(uSun.x * aspect, uSun.y);
  float side = exp(-abs(p.x - sp.x) * 0.9);
  c += twi * (uTwilight * exp(-uv.y * 3.2) * side * 0.5 + uAfterglow * exp(-uv.y * 1.5) * 0.16);

  // The sun: a broad scattering glow and a disc with a soft limb. Gold-white
  // by day, the twilight's orange as it sets.
  float d = length(p - sp);
  float up = smoothstep(-0.16, 0.02, e);
  vec3 sun = mix(uTwilight, uSunlight, smoothstep(0.0, 0.35, e));
  // Mixed toward, not added: gold added to blue is cyan, and a cyan sun is
  // nobody's.
  float halo = exp(-d * 3.6) * 0.3 + exp(-d * 11.0) * 0.45 + exp(-d * 34.0) * 0.6;
  c = mix(c, sun, clamp(halo * up, 0.0, 1.0));
  c = mix(c, vec3(1.0, 0.99, 0.95), smoothstep(0.03, 0.018, d) * up * day);

  // Cloud, drifting east: low, slow and sparse, so a page of panels over it
  // still reads as calm. Lit white by day, pink at twilight, a faint grey at
  // night where it only dims the sky.
  vec2 cp = vec2(p.x * 1.05 + uTime * 0.0035, p.y * 2.4);
  float n = fbm(cp + 0.6 * vec2(fbm(cp * 0.5 + 3.7), 0.0));
  float cover = smoothstep(0.5, 0.78, n) * smoothstep(0.04, 0.4, uv.y);
  float shade = smoothstep(0.5, 0.9, n);
  vec3 lit = mix(uCloud, uTwilight, twi * 0.55 * (1.0 - day * 0.6));
  vec3 cloud = mix(uNightH * 1.8, mix(lit * 0.86, lit, shade), max(day, twi));
  c = mix(c, cloud, cover * mix(0.18, 0.5, max(day, twi)));

  // The galaxy's band across the night: a faint diagonal of dust.
  float band = exp(-pow((uv.y - 0.72 + 0.3 * (uv.x - 0.5)) / 0.15, 2.0));
  float dust = fbm(p * vec2(2.2, 3.0) + 11.0);
  c += uNightH * band * (0.5 + dust) * (1.0 - day) * 0.55;

  // Darker at the corners by night, so the eye rests in the middle.
  c *= mix(0.86 + 0.14 * smoothstep(1.2, 0.25, length(uv - 0.5)), 1.0, day);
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

/* The grain, made once per page load: 128² of grey noise at one texel per
   device pixel. A data URL so the page needs no asset and no request. */
let grain: string | null = null
function grainURL(): string | null {
  if (grain) return grain
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 128
  const ctx = canvas.getContext('2d')
  if (!ctx) return null
  const image = ctx.createImageData(128, 128)
  for (let i = 0; i < image.data.length; i += 4) {
    const v = Math.random() * 255
    image.data[i] = image.data[i + 1] = image.data[i + 2] = v
    image.data[i + 3] = 255
  }
  ctx.putImageData(image, 0, 0)
  grain = canvas.toDataURL()
  return grain
}

/* How much of the night's stars are out at a sun elevation. */
function starlight(elevation: number): number {
  return Math.min(1, Math.max(0, (-elevation - 0.04) / 0.22))
}

function drawStars(faint: HTMLCanvasElement, bright: HTMLCanvasElement, color: RGB) {
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  const width = window.innerWidth
  const height = window.innerHeight
  const [r, g, b] = color.map((x) => Math.round(x * 255))
  for (const [canvas, wanted] of [
    [faint, false],
    [bright, true],
  ] as const) {
    canvas.width = Math.round(width * dpr)
    canvas.height = Math.round(height * dpr)
    const ctx = canvas.getContext('2d')
    if (!ctx) continue
    ctx.scale(dpr, dpr)
    for (const star of starField(width, height)) {
      if (star.bright !== wanted) continue
      if (star.bright) {
        // A faint halo first: a bright star is a point with light around it.
        // A gradient, not a second disc: a flat halo has an edge, and an
        // edge is what a stretched sky was taken apart to get rid of.
        const halo = ctx.createRadialGradient(star.x, star.y, 0, star.x, star.y, star.r * 4)
        halo.addColorStop(0, `rgba(${r}, ${g}, ${b}, ${star.alpha * 0.22})`)
        halo.addColorStop(1, `rgba(${r}, ${g}, ${b}, 0)`)
        ctx.fillStyle = halo
        ctx.beginPath()
        ctx.arc(star.x, star.y, star.r * 4, 0, Math.PI * 2)
        ctx.fill()
      }
      ctx.fillStyle = `rgba(${r}, ${g}, ${b}, ${star.alpha})`
      ctx.beginPath()
      ctx.arc(star.x, star.y, star.r, 0, Math.PI * 2)
      ctx.fill()
    }
  }
}

export function SkyField() {
  const { choice } = useTheme()
  const root = useRef<HTMLDivElement>(null)
  const field = useRef<HTMLCanvasElement>(null)
  const faint = useRef<HTMLCanvasElement>(null)
  const bright = useRef<HTMLCanvasElement>(null)
  const grainRef = useRef<HTMLDivElement>(null)
  // Read by the frame loop, so a change of theme moves the sun without
  // tearing the GL context down and building it again.
  const choiceRef = useRef<ThemeChoice>(choice)
  const redraw = useRef<() => void>(() => {})
  choiceRef.current = choice

  useEffect(() => {
    redraw.current()
  }, [choice])

  useEffect(() => {
    const container = root.current
    const canvas = field.current
    if (!container || !canvas || !faint.current || !bright.current) return
    const fail = () => container.remove()

    const palette = readPalette()
    const starColor = parseHex(getComputedStyle(document.documentElement).getPropertyValue('--sky-star'))
    const gl = palette
      ? canvas.getContext('webgl2', { antialias: false, alpha: false, depth: false, stencil: false, powerPreference: 'low-power' })
      : null
    if (!gl || !palette || !starColor) {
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
    const uSun = u('uSun')
    const uElev = u('uElev')
    UNIFORMS.forEach((name, i) => gl.uniform3fv(u(name), palette[i]!))

    const grainImage = grainURL()
    if (grainRef.current && grainImage) {
      const size = 128 / Math.min(window.devicePixelRatio || 1, 2)
      grainRef.current.style.backgroundImage = `url(${grainImage})`
      grainRef.current.style.backgroundSize = `${size}px ${size}px`
    }

    let starsDrawnFor = ''
    const resize = () => {
      const { width, height } = skyBufferSize(window.innerWidth, window.innerHeight)
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width
        canvas.height = height
      }
      gl.viewport(0, 0, width, height)
      gl.uniform2f(uRes, width, height)
      const key = `${window.innerWidth}x${window.innerHeight}@${window.devicePixelRatio}`
      if (key !== starsDrawnFor) {
        starsDrawnFor = key
        drawStars(faint.current!, bright.current!, starColor)
      }
    }
    resize()

    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    const epoch = performance.now()
    let frame = 0
    let last = 0
    let shownStars = -1

    const draw = (now: number) => {
      const hour = skyHour(choiceRef.current, new Date())
      const elevation = sunElevation(hour)
      const sun = sunPosition(hour)
      gl.uniform1f(uTime, (now - epoch) / 1000 + 400)
      gl.uniform2f(uSun, sun.x, sun.y)
      gl.uniform1f(uElev, elevation)
      gl.drawArrays(gl.TRIANGLES, 0, 3)
      // A style write only when it moves: once a minute at dusk, never at noon.
      const stars = Math.round(starlight(elevation) * 100) / 100
      if (stars !== shownStars) {
        shownStars = stars
        container.style.setProperty('--starlight', String(stars))
      }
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
      // undrawn buffer; the motion only while somebody can see it.
      draw(performance.now())
      if (!document.hidden && !reduced?.matches) frame = requestAnimationFrame(loop)
    }
    redraw.current = () => draw(performance.now())
    start()

    const onLost = (event: Event) => {
      event.preventDefault()
      cancelAnimationFrame(frame)
      fail()
    }
    window.addEventListener('resize', resize)
    document.addEventListener('visibilitychange', start)
    reduced?.addEventListener?.('change', start)
    canvas.addEventListener('webglcontextlost', onLost)
    container.classList.add('is-live')

    return () => {
      cancelAnimationFrame(frame)
      redraw.current = () => {}
      window.removeEventListener('resize', resize)
      document.removeEventListener('visibilitychange', start)
      reduced?.removeEventListener?.('change', start)
      canvas.removeEventListener('webglcontextlost', onLost)
      gl.deleteBuffer(buffer)
      gl.deleteProgram(program)
      gl.deleteShader(vs)
      gl.deleteShader(fs)
    }
  }, [])

  return (
    <div className="sky" ref={root} aria-hidden="true">
      <canvas className="sky-field" ref={field} />
      <canvas className="sky-stars" ref={faint} />
      <canvas className="sky-stars sky-stars-bright" ref={bright} />
      <div className="sky-grain" ref={grainRef} />
    </div>
  )
}
