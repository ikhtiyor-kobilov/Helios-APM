/*
 * The WebGL2 renderer behind the service map.
 *
 * Two draw calls per frame: one triangle strip pair per edge, and one
 * instanced quad per node. Both buffers are rebuilt every frame — a few
 * hundred nodes is tens of kilobytes of float, far cheaper than the branching
 * a partial-update path would add — which is what lets edge width and glow be
 * expressed in screen pixels while the camera zooms.
 *
 * Blending differs between the passes on purpose. Edges are additive so
 * crossing traffic brightens where it overlaps, the way a load map should
 * read. Nodes are alpha-blended so their dark core can sit over an edge and
 * hide it, which is what makes a node look like an object rather than a smear.
 *
 * Text is not drawn here. Glyph atlases in WebGL buy nothing at this scale, so
 * labels go on a 2D canvas stacked over this one, sharing the same camera.
 */

export interface Camera {
  /** Screen-space translation applied after scaling. */
  x: number
  y: number
  scale: number
}

export interface MapNodeView {
  id: string
  x: number
  y: number
  /** World-space radius. */
  radius: number
  color: [number, number, number]
  state: NodeState
  dim: number
}

/** 0 normal, 1 hovered, 2 selected. Passed as a float attribute. */
export type NodeState = 0 | 1 | 2

export interface MapEdgeView {
  ax: number
  ay: number
  bx: number
  by: number
  /** Screen-space width in CSS pixels. */
  width: number
  color: [number, number, number]
  alpha: number
}

export interface Scene {
  nodes: MapNodeView[]
  edges: MapEdgeView[]
  camera: Camera
  /** Seconds since the map opened, for the traffic-flow animation. */
  time: number
}

const EDGE_VERTEX_SOURCE = `#version 300 es
precision highp float;

in vec2 a_position;
in vec3 a_color;
in float a_alpha;
in float a_side;
in float a_along;
in float a_length;

uniform vec2 u_resolution;
uniform vec2 u_translate;
uniform float u_scale;

out vec3 v_color;
out float v_alpha;
out float v_side;
out float v_along;
out float v_length;

void main() {
  vec2 screen = a_position * u_scale + u_translate;
  gl_Position = vec4(
    screen.x / u_resolution.x * 2.0 - 1.0,
    1.0 - screen.y / u_resolution.y * 2.0,
    0.0, 1.0);

  v_color = a_color;
  v_alpha = a_alpha;
  v_side = a_side;
  v_along = a_along;
  v_length = a_length;
}
`

const EDGE_FRAGMENT_SOURCE = `#version 300 es
precision highp float;

in vec3 v_color;
in float v_alpha;
in float v_side;
in float v_along;
in float v_length;

uniform float u_time;

out vec4 fragColor;

void main() {
  // Feather the band across its width so a one-pixel edge is not aliased.
  float across = 1.0 - smoothstep(0.45, 1.0, abs(v_side));

  // A packet travelling from client to server: the direction of the call is
  // the one thing a static arrowhead reads worst at this density.
  float phase = fract(v_along * max(v_length, 1.0) / 120.0 - u_time * 0.4);
  float packet = smoothstep(0.86, 0.99, phase) * (1.0 - smoothstep(0.99, 1.0, phase));

  vec3 color = v_color * (0.85 + packet * 1.9);
  fragColor = vec4(color * v_alpha * across * (0.7 + packet * 1.1), 1.0);
}
`

const NODE_VERTEX_SOURCE = `#version 300 es
precision highp float;

in vec2 a_corner;

in vec2 i_center;
in float i_radius;
in vec3 i_color;
in float i_state;
in float i_dim;

uniform vec2 u_resolution;
uniform vec2 u_translate;
uniform float u_scale;
uniform float u_glowSpan;

out vec2 v_uv;
out vec3 v_color;
out float v_state;
out float v_dim;

void main() {
  v_uv = a_corner * u_glowSpan;
  v_color = i_color;
  v_state = i_state;
  v_dim = i_dim;

  vec2 world = i_center + a_corner * i_radius * u_glowSpan;
  vec2 screen = world * u_scale + u_translate;
  gl_Position = vec4(
    screen.x / u_resolution.x * 2.0 - 1.0,
    1.0 - screen.y / u_resolution.y * 2.0,
    0.0, 1.0);
}
`

const NODE_FRAGMENT_SOURCE = `#version 300 es
precision highp float;

in vec2 v_uv;
in vec3 v_color;
in float v_state;
in float v_dim;

out vec4 fragColor;

void main() {
  float d = length(v_uv);
  float aa = max(fwidth(d), 0.0015) * 1.3;

  float disc = 1.0 - smoothstep(1.0 - aa, 1.0 + aa, d);
  float ring = smoothstep(0.78 - aa, 0.85, d) * (1.0 - smoothstep(1.0 - aa, 1.0 + aa, d));
  float halo = exp(-max(d - 1.0, 0.0) * 5.0);

  float emphasis = v_state * 0.5;

  // The core is the page background tinted by the node's own hue: dark enough
  // to cut the edges behind it, coloured enough to be read at a glance.
  vec3 core = mix(vec3(0.043, 0.055, 0.078), v_color * 0.42, 0.42 + emphasis * 0.35);
  vec3 color = core * disc
             + v_color * ring * (1.15 + emphasis)
             + v_color * halo * (0.26 + emphasis * 0.6);

  float alpha = max(disc * 0.94, max(ring, halo * (0.3 + emphasis * 0.45)));
  alpha *= mix(1.0, 0.22, clamp(v_dim, 0.0, 1.0));

  if (alpha <= 0.001) discard;
  fragColor = vec4(color, alpha);
}
`

/** How far past the node radius the quad reaches, in radius units, to leave
 *  room for the halo. */
const GLOW_SPAN = 1.75

const EDGE_FLOATS_PER_VERTEX = 9 // position(2) color(3) alpha side along length
const EDGE_VERTICES = 6
const NODE_FLOATS_PER_INSTANCE = 8 // center(2) radius color(3) state dim

export class MapRenderer {
  private readonly gl: WebGL2RenderingContext
  private readonly edgeProgram: WebGLProgram
  private readonly nodeProgram: WebGLProgram
  private readonly edgeVAO: WebGLVertexArrayObject
  private readonly edgeBuffer: WebGLBuffer
  private readonly nodeVAO: WebGLVertexArrayObject
  private readonly nodeInstanceBuffer: WebGLBuffer
  private readonly nodeCornerBuffer: WebGLBuffer

  private edgeData = new Float32Array(0)
  private nodeData = new Float32Array(0)
  private width = 0
  private height = 0

  private constructor(gl: WebGL2RenderingContext) {
    this.gl = gl

    this.edgeProgram = linkProgram(gl, EDGE_VERTEX_SOURCE, EDGE_FRAGMENT_SOURCE)
    this.nodeProgram = linkProgram(gl, NODE_VERTEX_SOURCE, NODE_FRAGMENT_SOURCE)

    this.edgeBuffer = mustCreate(gl.createBuffer(), 'edge buffer')
    this.edgeVAO = mustCreate(gl.createVertexArray(), 'edge vertex array')
    gl.bindVertexArray(this.edgeVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.edgeBuffer)
    const stride = EDGE_FLOATS_PER_VERTEX * 4
    bindFloatAttribute(gl, this.edgeProgram, 'a_position', 2, stride, 0)
    bindFloatAttribute(gl, this.edgeProgram, 'a_color', 3, stride, 8)
    bindFloatAttribute(gl, this.edgeProgram, 'a_alpha', 1, stride, 20)
    bindFloatAttribute(gl, this.edgeProgram, 'a_side', 1, stride, 24)
    bindFloatAttribute(gl, this.edgeProgram, 'a_along', 1, stride, 28)
    bindFloatAttribute(gl, this.edgeProgram, 'a_length', 1, stride, 32)

    this.nodeCornerBuffer = mustCreate(gl.createBuffer(), 'node corner buffer')
    this.nodeInstanceBuffer = mustCreate(gl.createBuffer(), 'node instance buffer')
    this.nodeVAO = mustCreate(gl.createVertexArray(), 'node vertex array')
    gl.bindVertexArray(this.nodeVAO)

    gl.bindBuffer(gl.ARRAY_BUFFER, this.nodeCornerBuffer)
    // Two triangles covering -1..1, shared by every instance.
    gl.bufferData(
      gl.ARRAY_BUFFER,
      new Float32Array([-1, -1, 1, -1, -1, 1, -1, 1, 1, -1, 1, 1]),
      gl.STATIC_DRAW,
    )
    bindFloatAttribute(gl, this.nodeProgram, 'a_corner', 2, 8, 0)

    gl.bindBuffer(gl.ARRAY_BUFFER, this.nodeInstanceBuffer)
    const instanceStride = NODE_FLOATS_PER_INSTANCE * 4
    bindFloatAttribute(gl, this.nodeProgram, 'i_center', 2, instanceStride, 0, 1)
    bindFloatAttribute(gl, this.nodeProgram, 'i_radius', 1, instanceStride, 8, 1)
    bindFloatAttribute(gl, this.nodeProgram, 'i_color', 3, instanceStride, 12, 1)
    bindFloatAttribute(gl, this.nodeProgram, 'i_state', 1, instanceStride, 24, 1)
    bindFloatAttribute(gl, this.nodeProgram, 'i_dim', 1, instanceStride, 28, 1)

    gl.bindVertexArray(null)
    gl.disable(gl.DEPTH_TEST)
  }

  /** Returns null when WebGL2 is unavailable, so the caller can say so rather
   *  than showing an empty rectangle. */
  static create(canvas: HTMLCanvasElement): MapRenderer | null {
    const gl = canvas.getContext('webgl2', {
      alpha: true,
      antialias: true,
      premultipliedAlpha: true,
      powerPreference: 'low-power',
    })
    if (!gl) return null
    try {
      return new MapRenderer(gl)
    } catch {
      return null
    }
  }

  /** Sizes the drawing buffer. Width and height are CSS pixels. */
  resize(width: number, height: number, pixelRatio: number): void {
    const ratio = Math.min(Math.max(pixelRatio, 1), 2)
    this.width = width
    this.height = height
    const canvas = this.gl.canvas as HTMLCanvasElement
    const bufferWidth = Math.max(1, Math.round(width * ratio))
    const bufferHeight = Math.max(1, Math.round(height * ratio))
    if (canvas.width !== bufferWidth || canvas.height !== bufferHeight) {
      canvas.width = bufferWidth
      canvas.height = bufferHeight
    }
    this.gl.viewport(0, 0, bufferWidth, bufferHeight)
  }

  draw(scene: Scene): void {
    const gl = this.gl
    gl.clearColor(0, 0, 0, 0)
    gl.clear(gl.COLOR_BUFFER_BIT)
    gl.enable(gl.BLEND)

    this.drawEdges(scene)
    this.drawNodes(scene)
    gl.bindVertexArray(null)
  }

  private drawEdges(scene: Scene): void {
    const gl = this.gl
    const count = scene.edges.length
    if (count === 0) return

    const needed = count * EDGE_VERTICES * EDGE_FLOATS_PER_VERTEX
    if (this.edgeData.length < needed) this.edgeData = new Float32Array(needed)
    const data = this.edgeData

    let offset = 0
    for (const edge of scene.edges) {
      const dx = edge.bx - edge.ax
      const dy = edge.by - edge.ay
      const length = Math.hypot(dx, dy) || 1e-3
      // Width is a screen measurement, so convert it into world units against
      // the current zoom rather than letting edges vanish as the map opens out.
      const half = edge.width / 2 / scene.camera.scale
      const nx = (-dy / length) * half
      const ny = (dx / length) * half

      const corners: [number, number, number, number][] = [
        [edge.ax + nx, edge.ay + ny, -1, 0],
        [edge.bx + nx, edge.by + ny, -1, 1],
        [edge.ax - nx, edge.ay - ny, 1, 0],
        [edge.ax - nx, edge.ay - ny, 1, 0],
        [edge.bx + nx, edge.by + ny, -1, 1],
        [edge.bx - nx, edge.by - ny, 1, 1],
      ]

      for (const [x, y, side, along] of corners) {
        data[offset++] = x
        data[offset++] = y
        data[offset++] = edge.color[0]
        data[offset++] = edge.color[1]
        data[offset++] = edge.color[2]
        data[offset++] = edge.alpha
        data[offset++] = side
        data[offset++] = along
        data[offset++] = length
      }
    }

    gl.useProgram(this.edgeProgram)
    this.setCamera(this.edgeProgram, scene)
    gl.uniform1f(gl.getUniformLocation(this.edgeProgram, 'u_time'), scene.time)

    gl.bindVertexArray(this.edgeVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.edgeBuffer)
    gl.bufferData(gl.ARRAY_BUFFER, data.subarray(0, needed), gl.DYNAMIC_DRAW)
    gl.blendFunc(gl.ONE, gl.ONE)
    gl.drawArrays(gl.TRIANGLES, 0, count * EDGE_VERTICES)
  }

  private drawNodes(scene: Scene): void {
    const gl = this.gl
    const count = scene.nodes.length
    if (count === 0) return

    const needed = count * NODE_FLOATS_PER_INSTANCE
    if (this.nodeData.length < needed) this.nodeData = new Float32Array(needed)
    const data = this.nodeData

    let offset = 0
    for (const node of scene.nodes) {
      data[offset++] = node.x
      data[offset++] = node.y
      data[offset++] = node.radius
      data[offset++] = node.color[0]
      data[offset++] = node.color[1]
      data[offset++] = node.color[2]
      data[offset++] = node.state
      data[offset++] = node.dim
    }

    gl.useProgram(this.nodeProgram)
    this.setCamera(this.nodeProgram, scene)
    gl.uniform1f(gl.getUniformLocation(this.nodeProgram, 'u_glowSpan'), GLOW_SPAN)

    gl.bindVertexArray(this.nodeVAO)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.nodeInstanceBuffer)
    gl.bufferData(gl.ARRAY_BUFFER, data.subarray(0, needed), gl.DYNAMIC_DRAW)
    gl.blendFuncSeparate(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA, gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, count)
  }

  private setCamera(program: WebGLProgram, scene: Scene): void {
    const gl = this.gl
    gl.uniform2f(gl.getUniformLocation(program, 'u_resolution'), this.width, this.height)
    gl.uniform2f(
      gl.getUniformLocation(program, 'u_translate'),
      scene.camera.x,
      scene.camera.y,
    )
    gl.uniform1f(gl.getUniformLocation(program, 'u_scale'), scene.camera.scale)
  }

  destroy(): void {
    const gl = this.gl
    gl.deleteBuffer(this.edgeBuffer)
    gl.deleteBuffer(this.nodeInstanceBuffer)
    gl.deleteBuffer(this.nodeCornerBuffer)
    gl.deleteVertexArray(this.edgeVAO)
    gl.deleteVertexArray(this.nodeVAO)
    gl.deleteProgram(this.edgeProgram)
    gl.deleteProgram(this.nodeProgram)
  }
}

/* --- GL helpers ----------------------------------------------------------- */

function mustCreate<T>(value: T | null, what: string): T {
  if (value === null) throw new Error(`map: could not create the ${what}`)
  return value
}

function compileShader(gl: WebGL2RenderingContext, type: number, source: string): WebGLShader {
  const shader = mustCreate(gl.createShader(type), 'shader')
  gl.shaderSource(shader, source)
  gl.compileShader(shader)
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader)
    gl.deleteShader(shader)
    throw new Error(`map: shader failed to compile: ${log}`)
  }
  return shader
}

function linkProgram(gl: WebGL2RenderingContext, vertex: string, fragment: string): WebGLProgram {
  const program = mustCreate(gl.createProgram(), 'program')
  const vertexShader = compileShader(gl, gl.VERTEX_SHADER, vertex)
  const fragmentShader = compileShader(gl, gl.FRAGMENT_SHADER, fragment)

  gl.attachShader(program, vertexShader)
  gl.attachShader(program, fragmentShader)
  gl.linkProgram(program)
  // The shaders are owned by the program once linked.
  gl.deleteShader(vertexShader)
  gl.deleteShader(fragmentShader)

  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    const log = gl.getProgramInfoLog(program)
    gl.deleteProgram(program)
    throw new Error(`map: program failed to link: ${log}`)
  }
  return program
}

function bindFloatAttribute(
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
