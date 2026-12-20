/*
 * The flow map's WebGL painter.
 *
 * Reached only through `import()` from FlowMap, so three.js is not in the
 * bundle of a page that never shows a map. It paints, and only paints: where
 * things go is layout.ts, which node is under the pointer is FlowMap's hit
 * test over the same layout, and every word on the map is DOM drawn over
 * this canvas — text in a texture is blurry at every zoom but one.
 *
 * Three draw calls, whatever the size of the estate:
 *
 *   edges      one mesh of ribbons, a Bézier tessellated into quads with an
 *              arrowhead, coloured by the line's health;
 *   requests   one point cloud; each dot carries its line's four control
 *              points and walks the curve in the vertex shader, so moving
 *              twenty thousand of them costs one uniform per frame;
 *   nodes      one instanced quad per tier, drawn as a signed distance
 *              field: a disc, and around it the classic APM health ring —
 *              the share of the tier's nodes that are fine, warning, failing
 *              and critical, clockwise from the top — with a pulsing halo on
 *              a failing tier and two discs behind a closed group. A backend
 *              is a disc with a thin rim in its health colour.
 *
 * The camera is in CSS pixels with y down, like the SVG it sits beside; the
 * pan and zoom are a transform on one group, so a pan re-uploads nothing.
 */

import {
  AdditiveBlending,
  BufferAttribute,
  BufferGeometry,
  DoubleSide,
  Group,
  InstancedBufferAttribute,
  InstancedBufferGeometry,
  Mesh,
  OrthographicCamera,
  PlaneGeometry,
  Points,
  Scene,
  ShaderMaterial,
  WebGLRenderer,
} from 'three'

import type { Health } from '../lib/health'
import type { Curve } from './layout'
import { bezier, isErrorDot, phaseOf, tangent } from './particles'
import type { ParticlePlan } from './particles'

export type RGB = [number, number, number]

export interface MapPalette {
  panel: RGB
  raised: RGB
  faint: RGB
  accent: RGB
  flow: RGB
  ok: RGB
  warn: RGB
  error: RGB
  critical: RGB
  idle: RGB
}

export interface SceneNode {
  /** The circle's centre and radius, in layout units. */
  x: number
  y: number
  r: number
  health: Health
  /** Shares of the tier's nodes, 0..1: fine, warning, failing, critical.
   *  What is left of the ring is idle. Null for a backend, or a tier whose
   *  instances are unknown: then the ring is one arc in its health colour. */
  ring: [number, number, number, number] | null
  backend: boolean
  /** A closed group: drawn as a pile of discs. */
  stack: boolean
  dim: boolean
  selected: boolean
  hovered: boolean
}

export interface SceneEdge {
  curve: Curve
  width: number
  health: Health
  dim: boolean
  /** Asynchronous — a message onto a queue — drawn dashed, as a classic APM
   *  draws it: nobody waits at the far end of it. */
  dashed: boolean
  plan: ParticlePlan
}

export interface FlowScene {
  setGraph(nodes: readonly SceneNode[], edges: readonly SceneEdge[]): void
  setView(x: number, y: number, k: number): void
  resize(width: number, height: number): void
  setMotion(on: boolean): void
  dispose(): void
}

const HALO = 16
const SEGMENTS = 22

const NODE_VERTEX = /* glsl */ `
  uniform float uPad;
  attribute vec3 aCircle;
  attribute vec4 aRing;
  attribute vec3 aFill;
  attribute vec3 aRim;
  attribute vec4 aMeta;
  varying vec2 vLocal;
  varying float vR;
  varying vec4 vRing;
  varying vec3 vFill;
  varying vec3 vRim;
  varying vec4 vMeta;
  void main() {
    float extent = aCircle.z + uPad;
    vLocal = position.xy * 2.0 * extent;
    vR = aCircle.z;
    vRing = aRing;
    vFill = aFill;
    vRim = aRim;
    vMeta = aMeta;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(aCircle.xy + vLocal, 0.0, 1.0);
  }
`

const NODE_FRAGMENT = /* glsl */ `
  uniform float uTime;
  uniform float uPad;
  uniform float uPx;
  uniform vec3 uOk;
  uniform vec3 uWarn;
  uniform vec3 uError;
  uniform vec3 uCrit;
  uniform vec3 uIdle;
  uniform vec3 uAccent;
  varying vec2 vLocal;
  varying float vR;
  varying vec4 vRing;
  varying vec3 vFill;
  varying vec3 vRim;
  varying vec4 vMeta;
  const float TAU = 6.2831853;
  void main() {
    // meta: x = ring width (0 = a backend's rim), y = alpha,
    //       z = halo (failing), w = 1 selected, 0.5 hovered
    float ringW = vMeta.x;
    float alpha = vMeta.y;
    float halo = vMeta.z;
    float d = length(vLocal) - vR;
    float aa = uPx * 1.2;
    float body = 1.0 - smoothstep(-aa, aa, d);

    vec3 colour = vFill;
    if (ringW > 0.0) {
      // The health ring, clockwise from twelve o'clock, with a hairline gap
      // between segments so two of the same colour still read as two.
      float inner = vR - ringW;
      float band = smoothstep(inner - aa, inner + aa, length(vLocal)) * body;
      float a = fract(atan(vLocal.x, -vLocal.y) / TAU);
      vec3 seg = uIdle;
      float edge = 1.0;
      if (vRing.w > 0.0) {
        if (a < vRing.x) { seg = uOk; edge = min(a, vRing.x - a); }
        else if (a < vRing.y) { seg = uWarn; edge = min(a - vRing.x, vRing.y - a); }
        else if (a < vRing.z) { seg = uError; edge = min(a - vRing.y, vRing.z - a); }
        else if (a < vRing.w) { seg = uCrit; edge = min(a - vRing.z, vRing.w - a); }
        else { seg = uIdle; edge = min(a - vRing.w, 1.0 - a); }
      } else {
        seg = vRim;
      }
      // Gap in layout units, turned into a share of the circumference.
      float gap = smoothstep(0.0, uPx * 1.5 / (TAU * vR), edge - 0.9 / (TAU * vR));
      if (vRing.w <= 0.0) gap = 1.0;
      colour = mix(colour, seg, band * gap);
      // A dark hairline between the ring and the disc.
      float seam = 1.0 - smoothstep(0.0, aa * 1.5, abs(length(vLocal) - inner));
      colour = mix(colour, vFill * 0.6, seam * 0.8);
    } else {
      float rim = 1.0 - smoothstep(1.2 - aa, 1.2 + aa, abs(d + 1.2));
      colour = mix(colour, vRim, rim);
    }

    // Selection: an accent ring standing off the circle; hover: a soft one.
    float off = d - 4.5;
    float sel = (1.0 - smoothstep(1.1 - aa, 1.1 + aa, abs(off))) * step(0.75, vMeta.w);
    float hov = (1.0 - smoothstep(0.8 - aa, 0.8 + aa, abs(off))) * step(0.25, vMeta.w) * (1.0 - step(0.75, vMeta.w));

    // A failing tier breathes: a halo outside it, slow enough to read as a
    // state and not as an alarm going off.
    float pulse = 0.55 + 0.45 * sin(uTime * 2.6);
    // exp() never reaches zero: without this the glow is cut off at the
    // quad's square edge and a faint box breathes with it.
    float inQuad = 1.0 - smoothstep(uPad * 0.5, uPad, d);
    float glow = halo * exp(-max(d, 0.0) / 8.0) * pulse * (1.0 - body) * inQuad;

    // A soft shadow under a tier, a little below it: the disc sits on the
    // field rather than being printed on it. Backends stay flat.
    float drop = length(vLocal - vec2(0.0, 3.0)) - vR;
    float shade = ringW > 0.0 ? 0.32 * exp(-max(drop, 0.0) / 5.0) * (1.0 - body) * inQuad : 0.0;

    vec3 outside = mix(vRim, uAccent, max(sel, hov * 0.7));
    float ringA = max(sel, hov * 0.55);
    float lit = max(ringA, glow * 0.5);
    float a2 = max(body, max(lit, shade));
    if (a2 < 0.003) discard;
    // Outside the disc: the selection or the halo where there is one, the
    // shadow's black where there is not.
    vec3 around = lit >= shade ? outside : vec3(0.0);
    vec3 c = body > 0.0 ? mix(around, colour, body) : around;
    gl_FragColor = vec4(c, a2 * alpha);
  }
`

const EDGE_VERTEX = /* glsl */ `
  attribute vec4 aColor;
  varying vec4 vColor;
  void main() {
    vColor = aColor;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position.xy, 0.0, 1.0);
  }
`

const EDGE_FRAGMENT = /* glsl */ `
  varying vec4 vColor;
  void main() { gl_FragColor = vColor; }
`

const DOT_VERTEX = /* glsl */ `
  uniform float uTime;
  uniform float uK;
  uniform float uDpr;
  attribute vec4 aA;
  attribute vec4 aB;
  attribute vec2 aMotion;
  attribute vec4 aColor;
  attribute float aSize;
  varying vec4 vColor;
  varying float vFade;
  void main() {
    float t = fract(aMotion.x + uTime * aMotion.y);
    float u = 1.0 - t;
    vec2 p = u * u * u * aA.xy + 3.0 * u * u * t * aA.zw + 3.0 * u * t * t * aB.xy + t * t * t * aB.zw;
    vColor = aColor;
    vFade = smoothstep(0.0, 0.07, t) * (1.0 - smoothstep(0.93, 1.0, t));
    gl_Position = projectionMatrix * modelViewMatrix * vec4(p, 0.0, 1.0);
    gl_PointSize = clamp(aSize * uK, 1.6, 10.0) * uDpr;
  }
`

const DOT_FRAGMENT = /* glsl */ `
  varying vec4 vColor;
  varying float vFade;
  void main() {
    float r = length(gl_PointCoord - 0.5);
    float a = smoothstep(0.5, 0.12, r);
    if (a * vFade < 0.01) discard;
    // Additive: overlapping dots on a busy line brighten into a stream.
    gl_FragColor = vec4(vColor.rgb, a * vFade * vColor.a);
  }
`

function healthColour(p: MapPalette, h: Health): RGB {
  switch (h) {
    case 'ok':
      return p.ok
    case 'warn':
      return p.warn
    case 'error':
      return p.error
    case 'critical':
      return p.critical
    default:
      return p.idle
  }
}

function mix(a: RGB, b: RGB, t: number): RGB {
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]
}

export function createFlowScene(
  canvas: HTMLCanvasElement,
  palette: MapPalette,
  { dpr = 1, onLost }: { dpr?: number; onLost?: () => void } = {},
): FlowScene {
  const renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true, depth: false, stencil: false, premultipliedAlpha: true })
  renderer.setClearColor(0x000000, 0)
  const pixelRatio = Math.min(2, dpr)
  renderer.setPixelRatio(pixelRatio)

  const scene = new Scene()
  const camera = new OrthographicCamera(0, 1, 0, 1, -10, 10)
  const world = new Group()
  scene.add(world)

  const time = { value: 0 }
  const view = { x: 0, y: 0, k: 1 }

  const nodeMaterial = new ShaderMaterial({
    vertexShader: NODE_VERTEX,
    fragmentShader: NODE_FRAGMENT,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    side: DoubleSide,
    uniforms: {
      uTime: time,
      uPad: { value: HALO },
      uPx: { value: 1 },
      uOk: { value: palette.ok },
      uWarn: { value: palette.warn },
      uError: { value: palette.error },
      uCrit: { value: palette.critical },
      uIdle: { value: mix(palette.raised, palette.idle, 0.55) },
      uAccent: { value: palette.accent },
    },
  })
  const edgeMaterial = new ShaderMaterial({
    vertexShader: EDGE_VERTEX,
    fragmentShader: EDGE_FRAGMENT,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    side: DoubleSide,
  })
  const dotMaterial = new ShaderMaterial({
    vertexShader: DOT_VERTEX,
    fragmentShader: DOT_FRAGMENT,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    blending: AdditiveBlending,
    uniforms: { uTime: time, uK: { value: 1 }, uDpr: { value: pixelRatio } },
  })

  const plane = new PlaneGeometry(1, 1)
  let edgeMesh: Mesh | null = null
  let dotCloud: Points | null = null
  let nodeMesh: Mesh | null = null

  let motion = true
  let frame = 0
  let started = performance.now()
  let dirty = true

  const draw = () => {
    frame = 0
    if (motion) time.value = (performance.now() - started) / 1000
    world.position.set(view.x, view.y, 0)
    world.scale.set(view.k, view.k, 1)
    nodeMaterial.uniforms.uPx!.value = 1 / view.k
    dotMaterial.uniforms.uK!.value = view.k
    renderer.render(scene, camera)
    dirty = false
    if (motion) frame = requestAnimationFrame(draw)
  }
  const request = () => {
    dirty = true
    if (!frame) frame = requestAnimationFrame(draw)
  }

  const lost = (event: Event) => {
    event.preventDefault()
    cancelAnimationFrame(frame)
    frame = 0
    onLost?.()
  }
  canvas.addEventListener('webglcontextlost', lost)

  const drop = (object: Mesh | Points | null) => {
    if (!object) return
    world.remove(object)
    object.geometry.dispose()
  }

  function buildEdges(edges: readonly SceneEdge[]) {
    drop(edgeMesh)
    const quads = SEGMENTS + 1 // ribbon segments and the arrowhead
    const positions = new Float32Array(edges.length * quads * 6 * 3)
    const colours = new Float32Array(edges.length * quads * 6 * 4)
    let v = 0
    const put = (x: number, y: number, c: RGB, a: number) => {
      positions.set([x, y, 0], v * 3)
      colours.set([c[0], c[1], c[2], a], v * 4)
      v++
    }
    for (const edge of edges) {
      const quiet = edge.health === 'ok' || edge.health === 'idle'
      const colour = quiet ? mix(palette.faint, palette.flow, 0.35) : healthColour(palette, edge.health)
      const alpha = edge.dim ? 0.1 : quiet ? 0.5 : 0.88
      const half = edge.width / 2
      // Stop the ribbon short of the arrowhead so the two do not overlap
      // into a brighter knot at the tip.
      const end = 1 - Math.min(0.2, 9 / Math.max(1, Math.hypot(edge.curve[6] - edge.curve[0], edge.curve[7] - edge.curve[1])))
      let previous = bezier(edge.curve, 0)
      let previousNormal = normal(edge.curve, 0)
      for (let i = 1; i <= SEGMENTS; i++) {
        const t = (i / SEGMENTS) * end
        const point = bezier(edge.curve, t)
        const n = normal(edge.curve, t)
        // Dashed: every other segment is drawn with no area, which keeps the
        // buffer's stride the same for every line.
        const gap = edge.dashed && i % 2 === 0
        const w = gap ? 0 : half
        const a1: [number, number] = [previous[0] + previousNormal[0] * w, previous[1] + previousNormal[1] * w]
        const b1: [number, number] = [previous[0] - previousNormal[0] * w, previous[1] - previousNormal[1] * w]
        const a2: [number, number] = [point[0] + n[0] * w, point[1] + n[1] * w]
        const b2: [number, number] = [point[0] - n[0] * w, point[1] - n[1] * w]
        put(a1[0], a1[1], colour, alpha)
        put(b1[0], b1[1], colour, alpha)
        put(a2[0], a2[1], colour, alpha)
        put(b1[0], b1[1], colour, alpha)
        put(b2[0], b2[1], colour, alpha)
        put(a2[0], a2[1], colour, alpha)
        previous = point
        previousNormal = n
      }
      // The arrowhead: a triangle from the ribbon's end to the curve's end,
      // drawn as a quad with two coincident corners to keep the stride.
      const tip = bezier(edge.curve, 1)
      const n = normal(edge.curve, 1)
      const wing = Math.max(4.5, half * 2.2)
      const headAlpha = Math.min(1, alpha + 0.1)
      put(previous[0] + n[0] * wing, previous[1] + n[1] * wing, colour, headAlpha)
      put(previous[0] - n[0] * wing, previous[1] - n[1] * wing, colour, headAlpha)
      put(tip[0], tip[1], colour, headAlpha)
      put(tip[0], tip[1], colour, headAlpha)
      put(tip[0], tip[1], colour, headAlpha)
      put(tip[0], tip[1], colour, headAlpha)
    }
    const geometry = new BufferGeometry()
    geometry.setAttribute('position', new BufferAttribute(positions, 3))
    geometry.setAttribute('aColor', new BufferAttribute(colours, 4))
    edgeMesh = new Mesh(geometry, edgeMaterial)
    edgeMesh.frustumCulled = false
    world.add(edgeMesh)
  }

  function buildDots(edges: readonly SceneEdge[]) {
    drop(dotCloud)
    const total = edges.reduce((sum, e) => sum + e.plan.count, 0)
    const position = new Float32Array(total * 3)
    const a = new Float32Array(total * 4)
    const b = new Float32Array(total * 4)
    const motionAttr = new Float32Array(total * 2)
    const colour = new Float32Array(total * 4)
    const size = new Float32Array(total)
    let i = 0
    for (const edge of edges) {
      const { count, speed, errorShare } = edge.plan
      for (let d = 0; d < count; d++) {
        const failed = isErrorDot(d, errorShare)
        const c = failed ? palette.error : palette.flow
        a.set([edge.curve[0], edge.curve[1], edge.curve[2], edge.curve[3]], i * 4)
        b.set([edge.curve[4], edge.curve[5], edge.curve[6], edge.curve[7]], i * 4)
        motionAttr.set([phaseOf(d, count), speed * (0.9 + 0.2 * ((d * 0.37) % 1))], i * 2)
        colour.set([c[0], c[1], c[2], edge.dim ? 0.12 : failed ? 1 : 0.85], i * 4)
        size[i] = failed ? 4.2 : 3.2
        i++
      }
    }
    const geometry = new BufferGeometry()
    geometry.setAttribute('position', new BufferAttribute(position, 3))
    geometry.setAttribute('aA', new BufferAttribute(a, 4))
    geometry.setAttribute('aB', new BufferAttribute(b, 4))
    geometry.setAttribute('aMotion', new BufferAttribute(motionAttr, 2))
    geometry.setAttribute('aColor', new BufferAttribute(colour, 4))
    geometry.setAttribute('aSize', new BufferAttribute(size, 1))
    dotCloud = new Points(geometry, dotMaterial)
    dotCloud.frustumCulled = false
    world.add(dotCloud)
  }

  function buildNodes(nodes: readonly SceneNode[]) {
    drop(nodeMesh)
    const discs: { circle: [number, number, number]; ring: [number, number, number, number]; fill: RGB; rim: RGB; meta: [number, number, number, number] }[] = []
    for (const node of nodes) {
      const health = healthColour(palette, node.health)
      const alpha = node.dim ? 0.22 : 1
      const fill = node.selected || node.hovered ? palette.raised : mix(palette.panel, palette.raised, 0.4)
      if (node.stack) {
        // Two discs behind, down and to the right: a closed group reads as a
        // pile of the things in it before a word of its label is read.
        for (const step of [9, 4.5]) {
          discs.push({
            circle: [node.x + step, node.y + step * 0.6, node.r],
            ring: [0, 0, 0, 0],
            fill: mix(palette.panel, palette.faint, 0.06),
            rim: mix(palette.panel, health, 0.45),
            meta: [0, alpha * 0.9, 0, 0],
          })
        }
      }
      // Cumulative shares, so the shader walks them with four compares.
      const ring: [number, number, number, number] = node.ring
        ? (() => {
            const [ok, warn, error, critical] = node.ring
            return [ok, ok + warn, ok + warn + error, Math.max(1e-4, ok + warn + error + critical)]
          })()
        : [0, 0, 0, 0]
      const failing = node.health === 'error' || node.health === 'critical'
      discs.push({
        circle: [node.x, node.y, node.r],
        ring,
        fill,
        rim: health,
        meta: [node.backend ? 0 : Math.max(5, node.r * 0.3), alpha, failing && !node.dim ? 1 : 0, node.selected ? 1 : node.hovered ? 0.5 : 0],
      })
    }
    const geometry = new InstancedBufferGeometry()
    geometry.index = plane.index
    geometry.setAttribute('position', plane.getAttribute('position'))
    const circle = new Float32Array(discs.length * 3)
    const ring = new Float32Array(discs.length * 4)
    const fill = new Float32Array(discs.length * 3)
    const rim = new Float32Array(discs.length * 3)
    const meta = new Float32Array(discs.length * 4)
    discs.forEach((disc, i) => {
      circle.set(disc.circle, i * 3)
      ring.set(disc.ring, i * 4)
      fill.set(disc.fill, i * 3)
      rim.set(disc.rim, i * 3)
      meta.set(disc.meta, i * 4)
    })
    geometry.setAttribute('aCircle', new InstancedBufferAttribute(circle, 3))
    geometry.setAttribute('aRing', new InstancedBufferAttribute(ring, 4))
    geometry.setAttribute('aFill', new InstancedBufferAttribute(fill, 3))
    geometry.setAttribute('aRim', new InstancedBufferAttribute(rim, 3))
    geometry.setAttribute('aMeta', new InstancedBufferAttribute(meta, 4))
    geometry.instanceCount = discs.length
    nodeMesh = new Mesh(geometry, nodeMaterial)
    nodeMesh.frustumCulled = false
    world.add(nodeMesh)
  }

  return {
    setGraph(nodes, edges) {
      // Draw order: lines under the requests under the cards.
      buildEdges(edges)
      buildDots(edges)
      buildNodes(nodes)
      if (edgeMesh) edgeMesh.renderOrder = 0
      if (dotCloud) dotCloud.renderOrder = 1
      if (nodeMesh) nodeMesh.renderOrder = 2
      request()
    },
    setView(x, y, k) {
      view.x = x
      view.y = y
      view.k = k
      request()
    },
    resize(width, height) {
      renderer.setSize(width, height, false)
      camera.left = 0
      camera.right = width
      camera.top = 0
      camera.bottom = height
      camera.updateProjectionMatrix()
      request()
    },
    setMotion(on) {
      if (on === motion) return
      motion = on
      if (on) {
        started = performance.now() - time.value * 1000
        request()
      } else if (dirty) {
        request()
      }
    },
    dispose() {
      cancelAnimationFrame(frame)
      frame = 0
      canvas.removeEventListener('webglcontextlost', lost)
      drop(edgeMesh)
      drop(dotCloud)
      drop(nodeMesh)
      plane.dispose()
      nodeMaterial.dispose()
      edgeMaterial.dispose()
      dotMaterial.dispose()
      renderer.dispose()
    },
  }
}

function normal(c: Curve, t: number): [number, number] {
  const [dx, dy] = tangent(c, t)
  const length = Math.hypot(dx, dy) || 1
  return [-dy / length, dx / length]
}
