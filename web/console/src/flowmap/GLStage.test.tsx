import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import type { Topology, TopologyNode } from '../lib/api'
import { FlowMap } from './FlowMap'
import { centerOf, layoutTopology } from './layout'
import type { SceneEdge, SceneNode } from './glscene'

/*
 * The WebGL painter's wiring, with the GPU taken out: the scene is a recorder,
 * so what is checked is what FlowMap hands it and how a pointer on the canvas
 * becomes a selection. The shaders themselves are seen in a browser.
 */

const calls = vi.hoisted(() => ({
  graphs: [] as { nodes: readonly SceneNode[]; edges: readonly SceneEdge[] }[],
  views: [] as number[][],
  motion: [] as boolean[],
  disposed: 0,
}))

vi.mock('./palette', () => ({
  mapPalette: () => {
    const c: [number, number, number] = [0.5, 0.5, 0.5]
    return { panel: c, raised: c, faint: c, accent: c, flow: c, ok: c, warn: c, error: c, critical: c, idle: c }
  },
}))

vi.mock('./glscene', () => ({
  createFlowScene: () => ({
    setGraph: (nodes: readonly SceneNode[], edges: readonly SceneEdge[]) => calls.graphs.push({ nodes, edges }),
    setView: (x: number, y: number, k: number) => calls.views.push([x, y, k]),
    resize: () => {},
    setMotion: (on: boolean) => calls.motion.push(on),
    dispose: () => {
      calls.disposed++
    },
  }),
}))

const node = (name: string, error_rate = 0): TopologyNode => ({
  name,
  kind: 'service',
  environments: null,
  versions: null,
  last_seen: '',
  calls: 100,
  errors: 100 * error_rate,
  error_rate,
  calls_per_sec: 2,
  latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 },
})

const topology: Pick<Topology, 'nodes' | 'edges'> = {
  nodes: [node('checkout', 0.3), node('payment')],
  edges: [
    {
      client: 'checkout',
      server: 'payment',
      connection_type: 'http',
      timeout_rate: 0,
      calls: 100,
      errors: 10,
      error_rate: 0.1,
      calls_per_sec: 2,
      latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 },
    },
  ],
}

beforeEach(() => {
  calls.graphs = []
  calls.views = []
  calls.motion = []
  calls.disposed = 0
  vi.stubGlobal('WebGL2RenderingContext', function WebGL2RenderingContext() {})
  // A pointer fireEvent makes up is not one the document is tracking, and
  // jsdom refuses to capture it, as a browser would. A real press always is.
  vi.spyOn(Element.prototype, 'setPointerCapture').mockImplementation(() => {})
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function draw(onSelect = vi.fn(), placesKey?: string) {
  const view = render(
    <I18nProvider initial="en">
      <FlowMap topology={topology} selected={null} onSelect={onSelect} placesKey={placesKey} />
    </I18nProvider>,
  )
  return { ...view, onSelect }
}

describe('the WebGL flow map', () => {
  it('hands the scene every card and every line, with the requests planned', async () => {
    draw()
    await waitFor(() => expect(calls.graphs.length).toBeGreaterThan(0))
    const { nodes, edges } = calls.graphs.at(-1)!
    expect(nodes).toHaveLength(2)
    expect(nodes.find((n) => n.health === 'critical')).toBeDefined()
    expect(edges).toHaveLength(1)
    expect(edges[0]!.plan.count).toBeGreaterThan(0)
    expect(edges[0]!.plan.errorShare).toBeCloseTo(0.1)
    expect(calls.views.length).toBeGreaterThan(0)
  })

  it('selects the card under a click on the canvas, and clears on empty ground', async () => {
    const { container, onSelect } = draw()
    await waitFor(() => expect(calls.graphs.length).toBeGreaterThan(0))
    const stage = container.querySelector('.flowgl') as HTMLElement
    const canvas = container.querySelector('canvas') as HTMLCanvasElement
    canvas.getBoundingClientRect = () => ({ left: 0, top: 0, right: 900, bottom: 560, width: 900, height: 560, x: 0, y: 0, toJSON: () => {} })
    const [x, y, k] = calls.views.at(-1)!
    // Where the arrangement put the card: its circle's centre.
    const card = centerOf(layoutTopology(topology).nodes.find((p) => p.node.name === 'checkout')!)
    const at = { clientX: x! + card.x * k!, clientY: y! + card.y * k! }
    fireEvent.pointerDown(stage, { button: 0, ...at })
    fireEvent.pointerUp(stage, at)
    expect(onSelect).toHaveBeenCalledWith('checkout')

    fireEvent.pointerDown(stage, { button: 0, clientX: 2, clientY: 2 })
    fireEvent.pointerUp(stage, { clientX: 2, clientY: 2 })
    expect(onSelect).toHaveBeenLastCalledWith(null)
  })

  it('moves a tier dragged by hand, keeps it there, and auto-arrange puts it back', async () => {
    window.localStorage.removeItem('sirius.map.places:test')
    const { container, onSelect } = draw(vi.fn(), 'test')
    await waitFor(() => expect(calls.graphs.length).toBeGreaterThan(0))
    const stage = container.querySelector('.flowgl') as HTMLElement
    const canvas = container.querySelector('canvas') as HTMLCanvasElement
    canvas.getBoundingClientRect = () => ({ left: 0, top: 0, right: 900, bottom: 560, width: 900, height: 560, x: 0, y: 0, toJSON: () => {} })
    const [x, y, k] = calls.views.at(-1)!
    const before = layoutTopology(topology).nodes.find((p) => p.node.name === 'checkout')!
    const card = centerOf(before)
    const from = { clientX: x! + card.x * k!, clientY: y! + card.y * k! }
    const to = { clientX: from.clientX, clientY: from.clientY + 400 * k! }
    fireEvent.pointerDown(stage, { button: 0, ...from })
    fireEvent.pointerMove(stage, to)
    fireEvent.pointerUp(stage, to)
    // A drag is not a click.
    expect(onSelect).not.toHaveBeenCalled()
    const saved = JSON.parse(window.localStorage.getItem('sirius.map.places:test') ?? '{}') as Record<string, [number, number]>
    expect(saved.checkout).toBeDefined()
    expect(saved.checkout![1]).toBeGreaterThan(before.y + 300)
    // The view did not pan while the tier moved.
    expect(calls.views.at(-1)).toEqual([x, y, k])

    fireEvent.click(screen.getByRole('button', { name: 'Auto-arrange' }))
    expect(window.localStorage.getItem('sirius.map.places:test')).toBeNull()
  })

  it("prints an application map's label but keeps the node's name for selection", async () => {
    const onSelect = vi.fn()
    render(
      <I18nProvider initial="en">
        <FlowMap
          topology={topology}
          selected={null}
          onSelect={onSelect}
          nodeLabels={new Map([['payment', 'payment · unassigned services']])}
        />
      </I18nProvider>,
    )
    const card = await screen.findByRole('button', { name: /^payment:/ })
    // The name and its owner each on a line of their own, neither cut into
    // the other: one string cut in the middle read "storefron…ed services".
    expect(card.querySelector('.flow-label-name')).toHaveTextContent(/^payment$/)
    expect(card.querySelector('.flow-label-sub')).toHaveTextContent(/^unassigned services$/)
    fireEvent.click(card)
    expect(onSelect).toHaveBeenCalledWith('payment')
  })

  it("dims another application's service without taking hover away", async () => {
    render(
      <I18nProvider initial="en">
        <FlowMap topology={topology} selected={null} onSelect={vi.fn()} muted={['payment']} />
      </I18nProvider>,
    )
    await waitFor(() => expect(calls.graphs.length).toBeGreaterThan(0))
    // Scene nodes carry no names; with nothing hovered or selected, the one
    // dimmed card can only be the muted one.
    const { nodes } = calls.graphs.at(-1)!
    expect(nodes.filter((n) => n.dim)).toHaveLength(1)
    expect(nodes.filter((n) => !n.dim)).toHaveLength(1)
  })

  it('keeps every card reachable from the keyboard', async () => {
    const { onSelect } = draw()
    const payment = await screen.findByRole('button', { name: /^payment:/ })
    fireEvent.click(payment)
    expect(onSelect).toHaveBeenCalledWith('payment')
  })

  it('lets the GPU go when the map does', async () => {
    const { unmount } = draw()
    await waitFor(() => expect(calls.graphs.length).toBeGreaterThan(0))
    unmount()
    expect(calls.disposed).toBe(1)
  })

  it('fits again when the stage narrows, so the last column stays on screen', async () => {
    // The side panel and the wide toggle change the stage's width and nothing
    // else; at estate scale the height is already at its cap, so a fit keyed
    // on the height alone kept the wide view and pushed the databases column
    // past the right edge.
    let width = 1400
    const observers: (() => void)[] = []
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(() => 560)
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private readonly callback: () => void) {}
        observe() {
          observers.push(this.callback)
        }
        disconnect() {}
      },
    )
    draw()
    await waitFor(() => expect(calls.views.length).toBeGreaterThan(0))
    const wide = calls.views.at(-1)!

    width = 900
    act(() => observers.forEach((notify) => notify()))
    await waitFor(() => expect(calls.views.at(-1)![0]).toBeLessThan(wide[0]!))
    vi.restoreAllMocks()
  })
})
