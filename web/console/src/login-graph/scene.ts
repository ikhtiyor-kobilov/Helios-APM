/*
 * The WebGL side of the login graph: buffers, uniforms and a frame loop.
 *
 * Reached only through `import()` from GraphBackdrop, so three.js is not in
 * the bundle of anybody already signed in. The decisions about timing and
 * intensity live in motion.ts and the picture in shaders.ts; this file builds
 * the buffers once from the topology and, each frame, writes a dozen
 * uniforms. Nothing per node or per particle is touched on the CPU after
 * that, except when a failure starts or the focus moves — and then only the
 * one small attribute that changed.
 *
 * Every word on the picture (labels, the hovered service's name) is DOM laid
 * over the canvas; this file only moves those elements to where their nodes
 * are. Text in a texture is blurry at every size but one.
 */

import {
  AdditiveBlending,
  BufferAttribute,
  BufferGeometry,
  LineSegments,
  PerspectiveCamera,
  Points,
  Scene,
  ShaderMaterial,
  Vector3,
  WebGLRenderer,
} from 'three'

import {
  approach,
  calmAfter,
  ease,
  failureLength,
  moodFor,
  ring,
  routeSwell,
  successCurve,
  type GraphPhase,
  type Mood,
  type Quality,
} from './motion'
import type { GraphPalette } from './palette'
import {
  DOT_FRAG,
  DUST_VERT,
  EDGE_VERT,
  FLAT_FRAG,
  NODE_FRAG,
  NODE_VERT,
  RING_FRAG,
  RING_VERT,
  TRAFFIC_VERT,
} from './shaders'
import { buildTopology, cascade, KIND, rng, type Cascade, type GraphNode, type Named, type Vec3 } from './topology'

export type Anchor = keyof Named

export interface FocusInfo {
  name: string
  kind: GraphNode['kind']
}

export interface GraphScene {
  setPhase(phase: GraphPhase): void
  /** Pointer in client pixels, or null when it has left the picture. */
  setPointer(x: number | null, y: number): void
  /** A click on the picture: emphasise that node's traffic for a while. */
  select(x: number, y: number): void
  dispose(): void
}

export interface SceneOptions {
  quality: Quality
  /** False under prefers-reduced-motion: a still frame, redrawn only when
   *  the layout or the focus changes. The picture stays; the motion goes. */
  animate: boolean
  /** Label elements, moved each frame to the node they name. */
  anchors: Partial<Record<Anchor, HTMLElement>>
  /** The hovered or selected node's label, moved with it. */
  focusLabel: HTMLElement | null
  onFocus(info: FocusInfo | null): void
  /** The GPU took the context away, or the device cannot keep up even at a
   *  reduced resolution. The component falls back to the CSS picture rather
   *  than leaving a black rectangle or a slideshow. */
  onLost(): void
}

/** Must match the breakpoint in login.css where the form becomes a column of
 *  its own: from there the graph is composed into the space beside it. */
const SPLIT = 1024
const FOV = 38
/** Curve resolution of an edge. Enough that the bend reads as a curve at the
 *  front of the picture; the far ones are a few pixels long anyway. */
const SEGMENTS = 10
const TRAIL = 4
const GOLD_TRAIL = 7
const GOLD_COMETS = 3
/** Seconds a click keeps a node's traffic emphasised. */
const SELECT_S = 4.5
/** Pixels within which the pointer finds a node. */
const PICK_PX = 26
/** Where a still frame is taken: after the intro, before any failure. */
const STILL_T = 3

const blend = {
  transparent: true,
  depthWrite: false,
  depthTest: false,
  blending: AdditiveBlending,
} as const

function attr(geometry: BufferGeometry, name: string, data: Float32Array, size = 1) {
  geometry.setAttribute(name, new BufferAttribute(data, size))
}

function bezier(a: Vec3, c: Vec3, b: Vec3, t: number): Vec3 {
  const s = 1 - t
  return [0, 1, 2].map((i) => s * s * a[i]! + 2 * s * t * c[i]! + t * t * b[i]!) as Vec3
}

export function createGraphScene(canvas: HTMLCanvasElement, palette: GraphPalette, options: SceneOptions): GraphScene {
  const { quality, animate } = options
  const topology = buildTopology(7, quality)
  const { nodes, edges, routes, named } = topology
  const random = rng(42)

  const renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: 'high-performance' })
  renderer.setClearColor(0x000000, 0)
  let dpr = Math.min(window.devicePixelRatio || 1, quality.maxDpr)
  renderer.setPixelRatio(dpr)

  const scene = new Scene()
  const camera = new PerspectiveCamera(FOV, 1, 0.5, 120)
  const lookAt = new Vector3(0, -0.4, -3)

  const v3 = (rgb: [number, number, number]) => new Vector3(...rgb)
  // One set of uniform objects shared by every material: a frame writes each
  // value once and all five programs see it.
  const U = {
    uTime: { value: 0 },
    uFlow: { value: 0 },
    uGlow: { value: 1 },
    uPx: { value: 1 },
    uIntro: { value: 0 },
    uFade: { value: 0 },
    uFlood: { value: 0 },
    uFocusNode: { value: -1 },
    uFocusMix: { value: 0 },
    uEmph: { value: 0.6 },
    uRoutes: { value: new Vector3() },
    uFailT: { value: -1e4 },
    uCBlue: { value: v3(palette.blue) },
    uCCyan: { value: v3(palette.cyan) },
    uCIce: { value: v3(palette.ice) },
    uCGold: { value: v3(palette.gold) },
    uCRed: { value: v3(palette.red) },
    uCHaze: { value: v3(palette.haze) },
  }

  // --- nodes ---------------------------------------------------------------
  const routeOf = new Float32Array(nodes.length).fill(-1)
  routes.forEach((route, r) => route.path.forEach((n) => (routeOf[n] = r)))
  const nodeGeo = new BufferGeometry()
  attr(nodeGeo, 'position', new Float32Array(nodes.flatMap((n) => n.position)), 3)
  attr(nodeGeo, 'aSize', new Float32Array(nodes.map((n) => n.size)))
  attr(nodeGeo, 'aKind', new Float32Array(nodes.map((n) => KIND[n.kind])))
  attr(nodeGeo, 'aRate', new Float32Array(nodes.map((n) => n.rate)))
  attr(nodeGeo, 'aPhase', new Float32Array(nodes.map((n) => n.phase)))
  attr(nodeGeo, 'aBorn', new Float32Array(nodes.map((n) => n.born)))
  attr(nodeGeo, 'aIndex', new Float32Array(nodes.map((_, i) => i)))
  attr(nodeGeo, 'aRoute', routeOf)
  const nodeHop = new Float32Array(nodes.length).fill(-1)
  const nodeFocus = new Float32Array(nodes.length)
  attr(nodeGeo, 'aHop', nodeHop)
  attr(nodeGeo, 'aFocus', nodeFocus)
  const nodeMat = new ShaderMaterial({ uniforms: U, vertexShader: NODE_VERT, fragmentShader: NODE_FRAG, ...blend })
  const nodePoints = new Points(nodeGeo, nodeMat)

  // --- edges ---------------------------------------------------------------
  const control = (from: number, to: number, bend: Vec3): Vec3 => {
    const [a, b] = [nodes[from]!.position, nodes[to]!.position]
    return [0, 1, 2].map((i) => (a[i]! + b[i]!) / 2 + bend[i]!) as Vec3
  }
  const routeOfEdge = new Map<number, number>()
  routes.forEach((route, r) => route.edges.forEach((e) => routeOfEdge.set(e, r)))
  const perEdge = SEGMENTS * 2
  const edgePos = new Float32Array(edges.length * perEdge * 3)
  const edgeT = new Float32Array(edges.length * perEdge)
  const edgeFrom = new Float32Array(edges.length * perEdge)
  const edgeTo = new Float32Array(edges.length * perEdge)
  const edgeRoute = new Float32Array(edges.length * perEdge)
  const edgeWeight = new Float32Array(edges.length * perEdge)
  const edgeHop = new Float32Array(edges.length * perEdge).fill(-1)
  edges.forEach((e, i) => {
    const [a, b] = [nodes[e.from]!.position, nodes[e.to]!.position]
    const c = control(e.from, e.to, e.bend)
    for (let s = 0; s < SEGMENTS; s++) {
      for (let k = 0; k < 2; k++) {
        const v = i * perEdge + s * 2 + k
        const t = (s + k) / SEGMENTS
        edgePos.set(bezier(a, c, b, t), v * 3)
        edgeT[v] = t
        edgeFrom[v] = e.from
        edgeTo[v] = e.to
        edgeRoute[v] = routeOfEdge.get(i) ?? -1
        edgeWeight[v] = e.weight
      }
    }
  })
  const edgeGeo = new BufferGeometry()
  attr(edgeGeo, 'position', edgePos, 3)
  attr(edgeGeo, 'aT', edgeT)
  attr(edgeGeo, 'aFrom', edgeFrom)
  attr(edgeGeo, 'aTo', edgeTo)
  attr(edgeGeo, 'aRoute', edgeRoute)
  attr(edgeGeo, 'aWeight', edgeWeight)
  attr(edgeGeo, 'aHop', edgeHop)
  const edgeMat = new ShaderMaterial({ uniforms: U, vertexShader: EDGE_VERT, fragmentShader: FLAT_FRAG, ...blend })
  const edgeLines = new LineSegments(edgeGeo, edgeMat)

  // --- traffic -------------------------------------------------------------
  interface Particle {
    a: Vec3
    b: Vec3
    c: Vec3
    seed: number
    speed: number
    lag: number
    trail: number
    from: number
    to: number
    edge: number
    route: number
    seg: number
    len: number
    bright: number
  }
  const particles: Particle[] = []
  edges.forEach((e, i) => {
    // Busy connections carry more: the count follows the weight, so the
    // gateways' fans are streams and a replica's line is the odd blip.
    const expected = e.weight * quality.traffic
    const count = Math.floor(expected) + (random() < expected % 1 ? 1 : 0)
    const a = nodes[e.from]!.position
    const b = nodes[e.to]!.position
    const c = control(e.from, e.to, e.bend)
    for (let p = 0; p < count; p++) {
      const seed = random()
      const speed = (0.1 + random() * 0.12) * (0.7 + e.weight * 0.6)
      const bright = random()
      for (let k = 0; k < TRAIL; k++) {
        particles.push({ a, b, c, seed, speed, lag: k * 0.016, trail: 1 - k / TRAIL, from: e.from, to: e.to, edge: i, route: -1, seg: 0, len: 1, bright })
      }
    }
  })
  routes.forEach((route, r) => {
    const len = route.edges.length
    for (let comet = 0; comet < GOLD_COMETS; comet++) {
      const seed = comet / GOLD_COMETS + random() * 0.05
      route.edges.forEach((e, seg) => {
        const from = route.path[seg]!
        const to = route.path[seg + 1]!
        const c = control(from, to, edges[e]!.bend)
        for (let k = 0; k < GOLD_TRAIL; k++) {
          particles.push({ a: nodes[from]!.position, b: nodes[to]!.position, c, seed, speed: 0.55, lag: k * 0.035, trail: 1 - k / GOLD_TRAIL, from, to, edge: e, route: r, seg, len, bright: 1 })
        }
      })
    }
  })
  const trafficGeo = new BufferGeometry()
  const pick3 = (f: (p: Particle) => Vec3) => new Float32Array(particles.flatMap(f))
  attr(trafficGeo, 'position', pick3((p) => p.a), 3)
  attr(trafficGeo, 'aB', pick3((p) => p.b), 3)
  attr(trafficGeo, 'aC', pick3((p) => p.c), 3)
  attr(trafficGeo, 'aMotion', new Float32Array(particles.flatMap((p) => [p.seed, p.speed, p.lag, p.trail])), 4)
  attr(trafficGeo, 'aPath', new Float32Array(particles.flatMap((p) => [p.from, p.to, p.route, p.seg])), 4)
  attr(trafficGeo, 'aMeta', new Float32Array(particles.flatMap((p) => [p.len, p.bright])), 2)
  const trafficHop = new Float32Array(particles.length).fill(-1)
  attr(trafficGeo, 'aHop', trafficHop)
  const trafficMat = new ShaderMaterial({ uniforms: U, vertexShader: TRAFFIC_VERT, fragmentShader: DOT_FRAG, ...blend })
  const traffic = new Points(trafficGeo, trafficMat)
  // The geometry's own bounds are the edges' start points; the particles
  // range along the whole curve. Culling is not worth a correct sphere.
  traffic.frustumCulled = false

  // --- rings and dust ------------------------------------------------------
  function makeRing(size: number) {
    const geometry = new BufferGeometry()
    attr(geometry, 'position', new Float32Array(3), 3)
    const material = new ShaderMaterial({
      uniforms: { uPx: U.uPx, uSize: { value: size }, uColor: { value: new Vector3() }, uRadius: { value: 0 }, uAlpha: { value: 0 } },
      vertexShader: RING_VERT,
      fragmentShader: RING_FRAG,
      ...blend,
    })
    const points = new Points(geometry, material)
    points.frustumCulled = false
    let at = -Infinity
    return {
      points,
      fire(node: number, colour: [number, number, number], now: number, scale = size) {
        geometry.attributes.position!.array.set(nodes[node]!.position)
        geometry.attributes.position!.needsUpdate = true
        material.uniforms.uColor!.value.set(...colour)
        material.uniforms.uSize!.value = scale
        at = now
      },
      update(now: number) {
        const { radius, glow } = ring(now - at)
        material.uniforms.uRadius!.value = radius
        material.uniforms.uAlpha!.value = glow
        points.visible = glow > 0
      },
      dispose() {
        geometry.dispose()
        material.dispose()
      },
    }
  }
  const failRing = makeRing(9)
  const burstRing = makeRing(5)

  const dustGeo = new BufferGeometry()
  attr(dustGeo, 'position', new Float32Array(Array.from({ length: quality.dust * 3 }, (_, i) => {
    const axis = i % 3
    return axis === 0 ? (random() - 0.5) * 64 : axis === 1 ? (random() - 0.5) * 30 : -34 + random() * 46
  })), 3)
  attr(dustGeo, 'aSeed', new Float32Array(Array.from({ length: quality.dust }, () => random())))
  const dustMat = new ShaderMaterial({ uniforms: U, vertexShader: DUST_VERT, fragmentShader: DOT_FRAG, ...blend })
  const dust = new Points(dustGeo, dustMat)
  dust.frustumCulled = false

  scene.add(dust, edgeLines, traffic, nodePoints, failRing.points, burstRing.points)

  // --- state ---------------------------------------------------------------
  let time = animate ? 0 : STILL_T
  let mood: Mood = moodFor('idle')
  let target: Mood = mood
  let phase: GraphPhase = 'idle'
  let failure: Cascade | null = null
  let failAt = -Infinity
  let nextFailAt = 3.4
  let successAt = -Infinity
  let hoverNode = -1
  let selectNode = -1
  let selectUntil = -Infinity
  let focusNode = -1
  const pointer = { x: 0, y: 0, tx: 0, ty: 0, clientX: 0, clientY: 0, inside: false }
  let width = 1
  let height = 1

  // Only nodes worth naming can be hovered: a replica or a far third party
  // under the pointer is a dot, not a service.
  const pickable = nodes.flatMap((n, i) => (n.kind === 'instance' || n.kind === 'external' ? [] : [i]))
  const neighbours: number[][] = nodes.map(() => [])
  for (const e of edges) {
    neighbours[e.from]!.push(e.to)
    neighbours[e.to]!.push(e.from)
  }
  const scratch = new Vector3()

  function screenOf(node: number): { x: number; y: number; visible: boolean } {
    scratch.set(...nodes[node]!.position).project(camera)
    return { x: ((scratch.x + 1) / 2) * width, y: ((1 - scratch.y) / 2) * height, visible: scratch.z < 1 && scratch.z > -1 }
  }

  function startFailure(origin: number) {
    failure = cascade(topology, origin, random)
    // A still frame cannot play the failure, so it shows it a moment in:
    // the origin red and the wave on its first edge.
    failAt = animate ? time : time - 1.2
    nodeHop.set(failure.nodeHops)
    edges.forEach((_, i) => edgeHop.fill(failure!.edgeHops[i]!, i * perEdge, (i + 1) * perEdge))
    particles.forEach((p, i) => (trafficHop[i] = p.route < 0 ? failure!.edgeHops[p.edge]! : -1))
    nodeGeo.attributes.aHop!.needsUpdate = true
    edgeGeo.attributes.aHop!.needsUpdate = true
    trafficGeo.attributes.aHop!.needsUpdate = true
    failRing.fire(origin, palette.red, time)
    nextFailAt = time + failureLength(failure.depth) + calmAfter(random)
  }

  function chooseOrigin(): number {
    // In front of the camera's middle distance, and not the auth service —
    // that one is kept for a real refusal, so it means something.
    const candidates = topology.failable.filter((i) => nodes[i]!.position[2] > -9 && i !== named.auth)
    return candidates[Math.floor(random() * candidates.length)]!
  }

  function setFocus(node: number) {
    if (node === focusNode) return
    focusNode = node
    if (node >= 0) {
      nodeFocus.fill(0)
      for (const n of neighbours[node]!) nodeFocus[n] = 1
      nodeGeo.attributes.aFocus!.needsUpdate = true
      U.uFocusNode.value = node
    }
    options.onFocus(node >= 0 ? { name: nodes[node]!.name, kind: nodes[node]!.kind } : null)
  }

  function nearestNode(x: number, y: number): number {
    let best = -1
    let bestD = PICK_PX
    for (const i of pickable) {
      const s = screenOf(i)
      if (!s.visible) continue
      const d = Math.hypot(s.x - x, s.y - y)
      if (d < bestD) [best, bestD] = [i, d]
    }
    return best
  }

  // --- layout --------------------------------------------------------------
  function resize() {
    width = window.innerWidth
    height = window.innerHeight
    renderer.setSize(width, height, false)
    camera.aspect = width / height
    // Compose the graph into the space beside the form: its centre sits in
    // the middle of the right-hand 60% on a wide screen and in the upper part
    // above the form on a narrow one. A view offset shifts the projection
    // without moving the camera, so the parallax still turns about the
    // graph's own centre.
    const split = width >= SPLIT
    const cx = split ? 0.7 : 0.5
    const cy = split ? 0.5 : 0.3
    camera.setViewOffset(width, height, (0.5 - cx) * width, (0.5 - cy) * height, width, height)
    // A narrow screen is a portrait one: stand back so the graph still fits
    // across it.
    camera.position.z = split ? 21 : 21 + Math.min(14, (SPLIT / Math.max(width, 320) - 1) * 9)
    camera.updateProjectionMatrix()
    U.uPx.value = (height * dpr) / (2 * Math.tan((FOV * Math.PI) / 360))
    if (!animate) requestDraw()
  }

  // --- frame ---------------------------------------------------------------
  function frame(dt: number) {
    if (animate) time += dt
    const flowRate = mood.speed
    mood = approach(mood, target, animate ? dt : 10)
    U.uTime.value = time
    U.uFlow.value += animate ? dt * flowRate : 0
    U.uIntro.value = time
    U.uGlow.value = mood.glow

    if (animate && time >= nextFailAt && phase !== 'success') startFailure(chooseOrigin())
    U.uFailT.value = failure ? time - failAt : -1e4

    for (let r = 0; r < 3; r++) {
      const glow = r < routes.length ? Math.min(1.4, routeSwell(time, r) + mood.gold) : 0
      U.uRoutes.value.setComponent(r, glow)
    }
    const { flood, fade } = successCurve(time - successAt)
    U.uFlood.value = flood
    U.uFade.value = fade
    failRing.update(time)
    burstRing.update(time)

    // Focus: a click outlasts a hover; the light eases in and out rather
    // than snapping to the new node.
    const selected = time < selectUntil ? selectNode : -1
    const wanted = selected >= 0 ? selected : hoverNode
    if (wanted >= 0 && wanted !== focusNode && (U.uFocusMix.value < 0.05 || !animate)) setFocus(wanted)
    const mixTarget = wanted >= 0 && wanted === focusNode ? 1 : 0
    const k = animate ? ease(dt, 0.18) : 1
    U.uFocusMix.value += (mixTarget - U.uFocusMix.value) * k
    U.uEmph.value += ((selected >= 0 ? 1.6 : 0.6) - U.uEmph.value) * k
    if (mixTarget === 0 && U.uFocusMix.value < 0.01 && focusNode >= 0 && wanted < 0) setFocus(-1)

    // The camera: a slow drift so the picture is never still, and a lean
    // towards the pointer that returns to rest when it leaves.
    const kp = animate ? ease(dt, 0.9) : 1
    pointer.x += ((pointer.inside ? pointer.tx : 0) - pointer.x) * kp
    pointer.y += ((pointer.inside ? pointer.ty : 0) - pointer.y) * kp
    const drift = animate ? time : 0
    camera.position.x = Math.sin(drift * 0.045) * 1.6 + pointer.x * 1.8
    camera.position.y = 0.8 + Math.sin(drift * 0.061 + 1) * 0.6 - pointer.y * 1.0
    camera.lookAt(lookAt)
    renderer.render(scene, camera)

    placeLabels()
  }

  function placeLabels() {
    for (const [key, el] of Object.entries(options.anchors) as [Anchor, HTMLElement][]) {
      const s = screenOf(named[key])
      el.style.transform = `translate3d(${s.x.toFixed(1)}px, ${s.y.toFixed(1)}px, 0)`
      el.style.visibility = s.visible ? '' : 'hidden'
    }
    const label = options.focusLabel
    if (label && focusNode >= 0) {
      const s = screenOf(focusNode)
      label.style.transform = `translate3d(${s.x.toFixed(1)}px, ${s.y.toFixed(1)}px, 0)`
      label.style.opacity = U.uFocusMix.value.toFixed(3)
    } else if (label) label.style.opacity = '0'
  }

  // --- loop ----------------------------------------------------------------
  let last = performance.now()
  // Frame-time guard: after the intro, average a few seconds of frames; too
  // slow steps the resolution down once, still too slow gives up the WebGL
  // picture for the CSS one.
  let sampled = 0
  let sampleSum = 0
  let stepsDown = 0
  function tick() {
    const now = performance.now()
    const dt = Math.min(0.1, Math.max(0, (now - last) / 1000))
    last = now
    frame(dt)
    if (time > 2.5 && stepsDown < 2) {
      sampleSum += dt
      if (++sampled === 150) {
        const mean = sampleSum / sampled
        sampled = 0
        sampleSum = 0
        if (mean > 1 / 28 && stepsDown === 0 && dpr > 1) {
          dpr = Math.max(1, dpr * 0.66)
          renderer.setPixelRatio(dpr)
          resize()
          stepsDown = 1
        } else if (mean > 1 / 16) {
          console.error('DBG slow', mean, dpr)
          stepsDown = 2
          options.onLost()
        } else stepsDown = 2
      }
    }
  }

  let drawQueued = 0
  function requestDraw() {
    if (drawQueued) return
    drawQueued = requestAnimationFrame(() => {
      drawQueued = 0
      frame(0)
    })
  }

  function onVisibility() {
    // A hidden tab draws nothing at all; coming back resumes from the same
    // moment rather than replaying the time it was away.
    if (!animate) return
    if (document.hidden) renderer.setAnimationLoop(null)
    else {
      last = performance.now()
      renderer.setAnimationLoop(tick)
    }
  }

  function onLost(event: Event) {
    console.error('DBG ctxlost')
    event.preventDefault()
    options.onLost()
  }

  window.addEventListener('resize', resize)
  document.addEventListener('visibilitychange', onVisibility)
  canvas.addEventListener('webglcontextlost', onLost)
  resize()
  if (animate) renderer.setAnimationLoop(tick)
  else requestDraw()

  return {
    setPhase(next) {
      if (next === phase) return
      phase = next
      target = moodFor(next)
      // A refusal is a failure at the auth service: the page answering in
      // its own language that the request did not get through.
      if (next === 'error') startFailure(named.auth)
      if (next === 'success') {
        successAt = time
        burstRing.fire(named.gateway, palette.gold, time, 16)
      }
      if (!animate) requestDraw()
    },
    setPointer(x, y) {
      if (x === null) {
        pointer.inside = false
        hoverNode = -1
      } else {
        pointer.inside = true
        pointer.tx = (x / width) * 2 - 1
        pointer.ty = (y / height) * 2 - 1
        hoverNode = nearestNode(x, y)
      }
      if (!animate) requestDraw()
    },
    select(x, y) {
      const node = nearestNode(x, y)
      if (node < 0) return
      selectNode = node
      selectUntil = time + (animate ? SELECT_S : Infinity)
      if (!animate) requestDraw()
    },
    dispose() {
      renderer.setAnimationLoop(null)
      cancelAnimationFrame(drawQueued)
      window.removeEventListener('resize', resize)
      document.removeEventListener('visibilitychange', onVisibility)
      canvas.removeEventListener('webglcontextlost', onLost)
      for (const g of [nodeGeo, edgeGeo, trafficGeo, dustGeo]) g.dispose()
      for (const m of [nodeMat, edgeMat, trafficMat, dustMat]) m.dispose()
      failRing.dispose()
      burstRing.dispose()
      renderer.dispose()
    },
  }
}
