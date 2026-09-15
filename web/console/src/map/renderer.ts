/*
 * The WebGL2 traffic layer behind the service map.
 *
 * Edges only. One draw call per frame, rebuilt from scratch — a few thousand
 * vertices is tens of kilobytes of float, far cheaper than the branching a
 * partial-update path would add — which is what lets an edge's width and its
 * flow animation be expressed in screen pixels while the camera zooms.
 *
 * Blending is additive on purpose: crossing traffic brightens where it
 * overlaps, the way a load map should read.
 *
 * The nodes are not drawn here. They used to be, as instanced discs, and a
 * disc is exactly as much as a shader can say without a glyph atlas: one
 * colour and one size. A node now has to carry a name, a silhouette and three
 * numbers, so it moved to the 2D canvas stacked over this one, which shares
 * the same camera and has the browser's own text rendering. See nodeArt.ts.
 */

export interface Camera {
  /** Screen-space translation applied after scaling. */
  x: number
  y: number
  scale: number
}

/** 0 normal, 1 hovered, 2 selected. The 2D layer draws the node itself; this
 *  is here because both layers speak the same vocabulary about one. */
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

const EDGE_FLOATS_PER_VERTEX = 9 // position(2) color(3) alpha side along length
const EDGE_VERTICES = 6

export class MapRenderer {
  private readonly gl: WebGL2RenderingContext
  private readonly edgeProgram: WebGLProgram
  private readonly edgeVAO: WebGLVertexArrayObject
  private readonly edgeBuffer: WebGLBuffer

  private edgeData = new Float32Array(0)
  private width = 0
  private height = 0

  private constructor(gl: WebGL2RenderingContext) {
    this.gl = gl

    this.edgeProgram = linkProgram(gl, EDGE_VERTEX_SOURCE, EDGE_FRAGMENT_SOURCE)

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
    gl.deleteVertexArray(this.edgeVAO)
    gl.deleteProgram(this.edgeProgram)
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
