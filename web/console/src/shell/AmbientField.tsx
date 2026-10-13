import { useEffect, useRef } from 'react'

/*
 * The light behind the console.
 *
 * A slow corona of violet plasma in the upper corner and a dusting of far
 * stars, drawn by one fragment shader on a full-screen triangle behind
 * everything. It is atmosphere, not information, so it is held to rules that
 * keep it from costing the information anything:
 *
 *   - raw WebGL, no library: the console already ships three.js for the login
 *     scene, and that stays a lazy chunk the working screens never load;
 *   - drawn at a fraction of the screen's resolution and scaled up, because a
 *     field this soft has no detail to lose;
 *   - capped at 24 frames a second, and stopped outright when the tab is
 *     hidden;
 *   - one still frame and no animation under prefers-reduced-motion;
 *   - when WebGL is missing or its context is lost, the CSS gradient on the
 *     wrapper (shell.css) is what shows, and nothing else changes.
 */

const VERTEX = `
attribute vec2 a_pos;
void main() { gl_Position = vec4(a_pos, 0.0, 1.0); }
`

const FRAGMENT = `
precision mediump float;
uniform vec2 u_res;
uniform float u_time;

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
  for (int i = 0; i < 5; i++) {
    v += a * noise(p);
    p = p * 2.03 + vec2(17.1, 9.2);
    a *= 0.5;
  }
  return v;
}

void main() {
  vec2 uv = gl_FragCoord.xy / u_res;
  float aspect = u_res.x / u_res.y;
  vec2 p = vec2(uv.x * aspect, uv.y);
  float t = u_time * 0.018;

  // The sun sits just off the top-right corner; its corona is domain-warped
  // noise, so the light curls slowly instead of breathing in place.
  vec2 sun = vec2(aspect * 0.92, 1.08);
  vec2 d = p - sun;
  float r = length(d);
  vec2 warp = vec2(fbm(p * 1.6 + t), fbm(p * 1.6 - t + 4.0));
  float flame = fbm(d * 2.4 + warp * 1.7 + vec2(t * 1.3, -t));
  float corona = exp(-r * 2.5) * (0.45 + 1.1 * flame * flame);

  vec3 ember = vec3(0.545, 0.486, 0.965);
  vec3 deep = vec3(0.16, 0.10, 0.42);
  vec3 col = mix(deep, ember, smoothstep(0.2, 0.85, flame)) * corona * 0.55;

  // A faint cool counter-glow low on the left, so the field has depth rather
  // than a single hot corner.
  float cool = exp(-length(p - vec2(-0.1, -0.15)) * 2.2) * 0.07;
  col += vec3(0.37, 0.78, 0.95) * cool * (0.6 + 0.4 * fbm(p * 2.0 - t));

  // Far stars: sparse single points, still, a few of them twinkling. One
  // buffer pixel each, which the upscale softens into a dot rather than a
  // square.
  float s = hash(floor(gl_FragCoord.xy));
  float star = step(0.9988, s) * (0.3 + 0.7 * (0.5 + 0.5 * sin(u_time * (0.3 + s * 1.7) + s * 50.0)));
  col += vec3(0.88, 0.91, 1.0) * star * 0.22 * (1.0 - min(corona * 2.0, 1.0));

  gl_FragColor = vec4(col, 1.0);
}
`

const SCALE = 0.5
const FRAME_MS = 1000 / 24

function compile(gl: WebGLRenderingContext, type: number, source: string): WebGLShader | null {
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

export function AmbientField() {
  const canvas = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const node = canvas.current
    // No matchMedia means no way to honour reduced motion, and an environment
    // that old is not one to spend a GPU on: the CSS gradient stays.
    if (!node || typeof window.matchMedia !== 'function') return
    let context: WebGLRenderingContext | null = null
    try {
      context = node.getContext('webgl', {
        alpha: false,
        antialias: false,
        depth: false,
        stencil: false,
        powerPreference: 'low-power',
        preserveDrawingBuffer: false,
      })
    } catch {
      context = null
    }
    if (!context) return
    const gl = context

    const vs = compile(gl, gl.VERTEX_SHADER, VERTEX)
    const fs = compile(gl, gl.FRAGMENT_SHADER, FRAGMENT)
    const program = gl.createProgram()
    if (!vs || !fs || !program) return
    gl.attachShader(program, vs)
    gl.attachShader(program, fs)
    gl.linkProgram(program)
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return
    gl.useProgram(program)

    // One triangle that covers the screen: no seam down the diagonal, and
    // three vertices instead of six.
    const buffer = gl.createBuffer()
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW)
    const position = gl.getAttribLocation(program, 'a_pos')
    gl.enableVertexAttribArray(position)
    gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0)
    const uRes = gl.getUniformLocation(program, 'u_res')
    const uTime = gl.getUniformLocation(program, 'u_time')

    const still = window.matchMedia('(prefers-reduced-motion: reduce)')
    let frame = 0
    let last = 0
    let lost = false
    const started = performance.now()

    const resize = () => {
      const width = Math.max(1, Math.round(node.clientWidth * SCALE))
      const height = Math.max(1, Math.round(node.clientHeight * SCALE))
      if (node.width !== width || node.height !== height) {
        node.width = width
        node.height = height
        gl.viewport(0, 0, width, height)
      }
    }

    const draw = (now: number) => {
      if (lost) return
      resize()
      gl.uniform2f(uRes, node.width, node.height)
      // A reduced-motion reader gets the same field, held at one moment.
      gl.uniform1f(uTime, still.matches ? 42 : (now - started) / 1000)
      gl.drawArrays(gl.TRIANGLES, 0, 3)
    }

    const loop = (now: number) => {
      frame = requestAnimationFrame(loop)
      if (now - last < FRAME_MS) return
      last = now
      draw(now)
    }

    const start = () => {
      cancelAnimationFrame(frame)
      if (lost) return
      // One frame now, whatever happens next: the field is there from the
      // first paint, and a hidden or reduced-motion page keeps that frame.
      draw(performance.now())
      if (document.hidden || still.matches) return
      frame = requestAnimationFrame(loop)
    }

    const onVisibility = () => start()
    const onResize = () => {
      if (still.matches) draw(performance.now())
    }
    const onLost = (event: Event) => {
      event.preventDefault()
      lost = true
      cancelAnimationFrame(frame)
      node.dataset.lost = 'true'
    }

    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('resize', onResize)
    still.addEventListener('change', start)
    node.addEventListener('webglcontextlost', onLost)
    node.dataset.ready = 'true'
    start()

    return () => {
      cancelAnimationFrame(frame)
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('resize', onResize)
      still.removeEventListener('change', start)
      node.removeEventListener('webglcontextlost', onLost)
      gl.deleteBuffer(buffer)
      gl.deleteProgram(program)
      gl.deleteShader(vs)
      gl.deleteShader(fs)
    }
  }, [])

  return (
    <div className="ambient" aria-hidden="true">
      <canvas ref={canvas} className="ambient-canvas" />
    </div>
  )
}
