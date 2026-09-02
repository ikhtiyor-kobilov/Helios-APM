/*
 * The WebGL2 renderer behind the hero.
 *
 * Two draw calls a frame, the same shape as the console's service map: one
 * pass of quads for the edges, one instanced pass of discs for the nodes and
 * the spans travelling between them. The console draws the same picture from
 * live data; drawing it here with a different technique would mean two
 * renderers to keep looking alike.
 *
 * Both passes are additive. Traffic that crosses brightens where it overlaps,
 * which is the property that makes a busy path look busy without a legend.
 *
 * There is no text here. Labels are DOM elements stacked over the canvas: a
 * glyph atlas would be more code than the eight names on screen justify, and
 * real text is selectable and readable by a screen reader.
 */

export interface EdgeView {
  ax: number
  ay: number
  bx: number
  by: number
  /** Full width in device pixels. */
  width: number
  color: [number, number, number]
  alpha: number
}

export interface DiscView {
  x: number
  y: number
  /** Radius in device pixels. */
  radius: number
  color: [number, number, number]
  alpha: number
  /** 0 draws a soft particle, 1 a node with a bright core. */
  core: number
}

const EDGE_VERTEX = `#version 300 es
precision highp float;

in vec2 a_position;
in vec3 a_color;
in float a_alpha;
in float a_side;
in float a_along;

uniform vec2 u_resolution;

out vec3 v_color;
out float v_alpha;
out float v_side;
out float v_along;

void main() {
  gl_Position = vec4(
    a_position.x / u_resolution.x * 2.0 - 1.0,
    1.0 - a_position.y / u_resolution.y * 2.0,
    0.0, 1.0);

  v_color = a_color;
  v_alpha = a_alpha;
  v_side = a_side;
  v_along = a_along;
}
`

const EDGE_FRAGMENT = `#version 300 es
precision highp float;

in vec3 v_color;
in float v_alpha;
in float v_side;
in float v_along;

uniform float u_time;

out vec4 fragColor;

void main() {
  // Feather across the width so a thin edge is not a staircase.
  float across = 1.0 - smoothstep(0.25, 1.0, abs(v_side));

  // A slow sheen travelling from caller to callee. It says which way the call
  // goes, which an undirected line cannot.
  float sweep = fract(v_along - u_time * 0.13);
  float flow = smoothstep(0.86, 1.0, sweep) * 0.5;

  fragColor = vec4(v_color * (1.0 + flow), 1.0) * v_alpha * across;
}
`

const DISC_VERTEX = `#version 300 es
precision highp float;

in vec2 a_corner;
in vec2 a_center;
in float a_radius;
in vec3 a_color;
in float a_alpha;
in float a_core;

uniform vec2 u_resolution;

out vec2 v_corner;
out vec3 v_color;
out float v_alpha;
out float v_core;

void main() {
  vec2 position = a_center + a_corner * a_radius;
  gl_Position = vec4(
    position.x / u_resolution.x * 2.0 - 1.0,
    1.0 - position.y / u_resolution.y * 2.0,
    0.0, 1.0);

  v_corner = a_corner;
  v_color = a_color;
  v_alpha = a_alpha;
  v_core = a_core;
}
`

const DISC_FRAGMENT = `#version 300 es
precision highp float;

in vec2 v_corner;
in vec3 v_color;
in float v_alpha;
in float v_core;

out vec4 fragColor;

void main() {
  float distance = length(v_corner);
  if (distance > 1.0) discard;

  // A particle is all falloff; a node keeps a flat core so it reads as an
  // object with a halo rather than as a smudge.
  float halo = pow(1.0 - distance, 2.2);
  float core = 1.0 - smoothstep(0.34, 0.52, distance);
  float intensity = mix(halo, max(core, halo * 0.55), v_core);

  fragColor = vec4(v_color, 1.0) * intensity * v_alpha;
}
`

/** Floats per edge vertex: x, y, r, g, b, alpha, side, along. */
const EDGE_STRIDE = 8
/** Floats per disc instance: x, y, radius, r, g, b, alpha, core. */
const DISC_STRIDE = 8

export class HeroRenderer {
  private readonly gl: WebGL2RenderingContext
  private readonly edgeProgram: WebGLProgram
  private readonly discProgram: WebGLProgram
  private readonly edgeVAO: WebGLVertexArrayObject
  private readonly discVAO: WebGLVertexArrayObject
  private readonly edgeBuffer: WebGLBuffer
  private readonly discBuffer: WebGLBuffer
  private readonly cornerBuffer: WebGLBuffer

  private edgeVertices = 0
  private width = 0
  private height = 0
  private discs = new Float32Array(0)

  /** Returns null rather than throwing when WebGL2 is unavailable: an old
   *  browser or a blocked GPU should still get the page, without its hero. */
  static create(canvas: HTMLCanvasElement): HeroRenderer | null {
    const gl = canvas.getContext('webgl2', {
      alpha: true,
      antialias: false,
      depth: false,
      premultipliedAlpha: true,
      powerPreference: 'low-power',
    })
    if (!gl) return null

    try {
      return new HeroRenderer(gl)
    } catch {
      return null
    }
  }

  private constructor(gl: WebGL2RenderingContext) {
    this.gl = gl
    this.edgeProgram = link(gl, EDGE_VERTEX, EDGE_FRAGMENT)
    this.discProgram = link(gl, DISC_VERTEX, DISC_FRAGMENT)

    this.edgeBuffer = must(gl.createBuffer(), 'edge buffer')
    this.discBuffer = must(gl.createBuffer(), 'disc buffer')
    this.cornerBuffer = must(gl.createBuffer(), 'corner buffer')
    this.edgeVAO = must(gl.createVertexArray(), 'edge vao')
    this.discVAO = must(gl.createVertexArray(), 'disc vao')

    gl.bindVertexArray(this.edgeVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.edgeBuffer)
    const edgeStride = EDGE_STRIDE * 4
    attribute(gl, this.edgeProgram, 'a_position', 2, edgeStride, 0)
    attribute(gl, this.edgeProgram, 'a_color', 3, edgeStride, 8)
    attribute(gl, this.edgeProgram, 'a_alpha', 1, edgeStride, 20)
    attribute(gl, this.edgeProgram, 'a_side', 1, edgeStride, 24)
    attribute(gl, this.edgeProgram, 'a_along', 1, edgeStride, 28)

    gl.bindVertexArray(this.discVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.cornerBuffer)
    gl.bufferData(
      gl.ARRAY_BUFFER,
      new Float32Array([-1, -1, 1, -1, -1, 1, -1, 1, 1, -1, 1, 1]),
      gl.STATIC_DRAW,
    )
    attribute(gl, this.discProgram, 'a_corner', 2, 8, 0)

    gl.bindBuffer(gl.ARRAY_BUFFER, this.discBuffer)
    const discStride = DISC_STRIDE * 4
    attribute(gl, this.discProgram, 'a_center', 2, discStride, 0, 1)
    attribute(gl, this.discProgram, 'a_radius', 1, discStride, 8, 1)
    attribute(gl, this.discProgram, 'a_color', 3, discStride, 12, 1)
    attribute(gl, this.discProgram, 'a_alpha', 1, discStride, 24, 1)
    attribute(gl, this.discProgram, 'a_core', 1, discStride, 28, 1)

    gl.bindVertexArray(null)

    gl.disable(gl.DEPTH_TEST)
    gl.enable(gl.BLEND)
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE)
    gl.clearColor(0, 0, 0, 0)
  }

  /** Sizes the drawing buffer. Width and height are device pixels, already
   *  multiplied by the device pixel ratio by the caller, because the caller is
   *  the one that knows what it capped that ratio at. */
  resize(width: number, height: number): void {
    this.width = Math.max(1, Math.floor(width))
    this.height = Math.max(1, Math.floor(height))
    this.gl.canvas.width = this.width
    this.gl.canvas.height = this.height
    this.gl.viewport(0, 0, this.width, this.height)
  }

  /** Uploads the edges. They only move when the canvas resizes, so this is not
   *  part of the frame. */
  setEdges(edges: readonly EdgeView[]): void {
    const data = new Float32Array(edges.length * 6 * EDGE_STRIDE)
    let at = 0

    for (const edge of edges) {
      const dx = edge.bx - edge.ax
      const dy = edge.by - edge.ay
      const length = Math.hypot(dx, dy) || 1
      const nx = (-dy / length) * (edge.width / 2)
      const ny = (dx / length) * (edge.width / 2)

      const corners: [number, number, number, number][] = [
        [edge.ax + nx, edge.ay + ny, -1, 0],
        [edge.ax - nx, edge.ay - ny, 1, 0],
        [edge.bx + nx, edge.by + ny, -1, 1],
        [edge.bx + nx, edge.by + ny, -1, 1],
        [edge.ax - nx, edge.ay - ny, 1, 0],
        [edge.bx - nx, edge.by - ny, 1, 1],
      ]

      for (const [x, y, side, alongEdge] of corners) {
        data[at++] = x
        data[at++] = y
        data[at++] = edge.color[0]
        data[at++] = edge.color[1]
        data[at++] = edge.color[2]
        data[at++] = edge.alpha
        data[at++] = side
        data[at++] = alongEdge
      }
    }

    this.edgeVertices = edges.length * 6
    this.gl.bindBuffer(this.gl.ARRAY_BUFFER, this.edgeBuffer)
    this.gl.bufferData(this.gl.ARRAY_BUFFER, data, this.gl.DYNAMIC_DRAW)
  }

  /** Draws one frame. `time` is seconds since the hero started, and only the
   *  edge sheen uses it. */
  draw(discs: readonly DiscView[], time: number): void {
    const gl = this.gl
    gl.clear(gl.COLOR_BUFFER_BIT)

    if (this.edgeVertices > 0) {
      gl.useProgram(this.edgeProgram)
      uniform2f(gl, this.edgeProgram, 'u_resolution', this.width, this.height)
      uniform1f(gl, this.edgeProgram, 'u_time', time)
      gl.bindVertexArray(this.edgeVAO)
      gl.drawArrays(gl.TRIANGLES, 0, this.edgeVertices)
    }

    if (discs.length === 0) {
      gl.bindVertexArray(null)
      return
    }

    // Grown, never shrunk: the instance count varies every frame, and
    // reallocating a Float32Array per frame is the one avoidable allocation in
    // this loop.
    if (this.discs.length < discs.length * DISC_STRIDE) {
      this.discs = new Float32Array(discs.length * DISC_STRIDE * 2)
    }

    let at = 0
    for (const disc of discs) {
      this.discs[at++] = disc.x
      this.discs[at++] = disc.y
      this.discs[at++] = disc.radius
      this.discs[at++] = disc.color[0]
      this.discs[at++] = disc.color[1]
      this.discs[at++] = disc.color[2]
      this.discs[at++] = disc.alpha
      this.discs[at++] = disc.core
    }

    gl.useProgram(this.discProgram)
    uniform2f(gl, this.discProgram, 'u_resolution', this.width, this.height)
    gl.bindVertexArray(this.discVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.discBuffer)
    gl.bufferData(gl.ARRAY_BUFFER, this.discs.subarray(0, at), gl.DYNAMIC_DRAW)
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, discs.length)
    gl.bindVertexArray(null)
  }

  dispose(): void {
    const gl = this.gl
    gl.deleteBuffer(this.edgeBuffer)
    gl.deleteBuffer(this.discBuffer)
    gl.deleteBuffer(this.cornerBuffer)
    gl.deleteVertexArray(this.edgeVAO)
    gl.deleteVertexArray(this.discVAO)
    gl.deleteProgram(this.edgeProgram)
    gl.deleteProgram(this.discProgram)
  }
}

function link(gl: WebGL2RenderingContext, vertex: string, fragment: string): WebGLProgram {
  const program = must(gl.createProgram(), 'program')
  gl.attachShader(program, compile(gl, gl.VERTEX_SHADER, vertex))
  gl.attachShader(program, compile(gl, gl.FRAGMENT_SHADER, fragment))
  gl.linkProgram(program)

  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    throw new Error(`hero: program did not link: ${gl.getProgramInfoLog(program)}`)
  }
  return program
}

function compile(gl: WebGL2RenderingContext, kind: number, source: string): WebGLShader {
  const shader = must(gl.createShader(kind), 'shader')
  gl.shaderSource(shader, source)
  gl.compileShader(shader)

  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    throw new Error(`hero: shader did not compile: ${gl.getShaderInfoLog(shader)}`)
  }
  return shader
}

function attribute(
  gl: WebGL2RenderingContext,
  program: WebGLProgram,
  name: string,
  size: number,
  stride: number,
  offset: number,
  divisor = 0,
): void {
  const location = gl.getAttribLocation(program, name)
  if (location < 0) return

  gl.enableVertexAttribArray(location)
  gl.vertexAttribPointer(location, size, gl.FLOAT, false, stride, offset)
  if (divisor) gl.vertexAttribDivisor(location, divisor)
}

function uniform2f(
  gl: WebGL2RenderingContext,
  program: WebGLProgram,
  name: string,
  x: number,
  y: number,
): void {
  gl.uniform2f(gl.getUniformLocation(program, name), x, y)
}

function uniform1f(
  gl: WebGL2RenderingContext,
  program: WebGLProgram,
  name: string,
  value: number,
): void {
  gl.uniform1f(gl.getUniformLocation(program, name), value)
}

function must<T>(value: T | null, what: string): T {
  if (value === null) throw new Error(`hero: the GL context returned no ${what}`)
  return value
}
