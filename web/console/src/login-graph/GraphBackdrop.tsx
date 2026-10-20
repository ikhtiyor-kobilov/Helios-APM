import { useEffect, useRef, useState } from 'react'

import { useI18n } from '../i18n/I18nProvider'
import { graphPalette } from './palette'
import { qualityFor, SUCCESS_MS, type GraphPhase } from './motion'
import type { Anchor, FocusInfo, GraphScene } from './scene'
import './graph.css'

/*
 * The living service graph beside the login form: services, databases and
 * gateways with traffic running between them, a golden traced request
 * crossing the system now and then, and every so often one service failing
 * and the failure running back to its callers — what HELIOS is for, shown
 * rather than said.
 *
 * It is decoration, and it is built so that nothing about signing in depends
 * on it. The form is ordinary HTML beside it — password managers, screen
 * readers and autofill see exactly what they would without it — the canvas
 * never takes a pointer event (hover and click are read from the window and
 * ignored over the form), and the backdrop degrades in steps rather than
 * failing:
 *
 *   live   WebGL, animated
 *   live   WebGL, one still frame         (prefers-reduced-motion)
 *   still  CSS picture from the tokens    (no WebGL, a low-end device, a lost
 *                                          GPU, or frames it cannot keep up)
 *
 * The CSS picture is always underneath, so the page never flashes empty while
 * the scene's chunk downloads; the canvas fades in over it once it draws.
 */

type Mode = 'still' | 'starting' | 'live'

interface Props {
  phase: GraphPhase
  /** Called once the success sequence has played (or at once, when there is
   *  none to play). The parent navigates here. */
  onSettled: () => void
}

/** The labels on the picture and the node each hangs from. Values only — the
 *  words are looked up at render, in the reader's language. */
const LABELS: [Anchor, string][] = [
  ['gateway', 'login.graph.gateway'],
  ['auth', 'login.graph.auth'],
  ['payment', 'login.graph.payment'],
  ['postgres', 'login.graph.postgres'],
  ['orders', 'login.graph.trace'],
]

/** Anything marked with this attribute (the login panel) is not the
 *  picture: the pointer over it neither leans the camera nor picks a node. */
export const IGNORE_ATTR = 'data-graph-ignore'

function hasWebGL(): boolean {
  return typeof window !== 'undefined' && 'WebGL2RenderingContext' in window
}

function prefersReducedMotion(): boolean {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
}

function overForm(event: Event): boolean {
  return event.target instanceof Element && event.target.closest(`[${IGNORE_ATTR}]`) !== null
}

export function GraphBackdrop({ phase, onSettled }: Props) {
  const { t } = useI18n()
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const sceneRef = useRef<GraphScene | null>(null)
  const anchorRefs = useRef<Partial<Record<Anchor, HTMLElement>>>({})
  const focusRef = useRef<HTMLDivElement>(null)
  const [quality] = useState(() =>
    hasWebGL()
      ? qualityFor(
          window.innerWidth,
          navigator.hardwareConcurrency,
          (navigator as Navigator & { deviceMemory?: number }).deviceMemory,
        )
      : null,
  )
  const [mode, setMode] = useState<Mode>(() => (quality ? 'starting' : 'still'))
  const [focus, setFocus] = useState<FocusInfo | null>(null)
  // Read once: a preference flipped mid-sign-in is not worth a restart.
  const [motion] = useState(() => !prefersReducedMotion())

  const phaseRef = useRef(phase)
  const settledRef = useRef(onSettled)
  useEffect(() => {
    settledRef.current = onSettled
  }, [onSettled])

  // Start the scene. Once, on mount: everything later is a message to it.
  useEffect(() => {
    if (!quality) return
    const palette = graphPalette()
    if (!palette) {
      console.error('DBG palette')
      setMode('still')
      return
    }
    let cancelled = false
    let scene: GraphScene | null = null
    const stop = () => {
      scene?.dispose()
      scene = null
      sceneRef.current = null
    }
    import('./scene')
      .then(({ createGraphScene }) => {
        if (cancelled || !canvasRef.current) return
        scene = createGraphScene(canvasRef.current, palette, {
          quality,
          animate: motion,
          anchors: anchorRefs.current,
          focusLabel: focusRef.current,
          onFocus: setFocus,
          onLost: () => {
            console.error('DBG lost')
            stop()
            setMode('still')
          },
        })
        sceneRef.current = scene
        scene.setPhase(phaseRef.current)
        setMode('live')
      })
      // A failed chunk download, a refused context and a shader the driver
      // will not compile all end the same way: the CSS picture stays.
      .catch((e) => {
        console.error('DBG catch', e?.stack ?? e)
        if (!cancelled) setMode('still')
      })
    return () => {
      cancelled = true
      stop()
    }
  }, [quality, motion])

  useEffect(() => {
    phaseRef.current = phase
    sceneRef.current?.setPhase(phase)
  }, [phase])

  // Hover and click come from a mouse only: on touch, the "pointer" is a
  // finger that has just tapped a field, and a graph lurching towards it is
  // noise.
  useEffect(() => {
    if (mode !== 'live') return
    const onMove = (event: PointerEvent) => {
      if (event.pointerType !== 'mouse') return
      if (overForm(event)) sceneRef.current?.setPointer(null, 0)
      else sceneRef.current?.setPointer(event.clientX, event.clientY)
    }
    const onLeave = (event: PointerEvent) => {
      if (!event.relatedTarget) sceneRef.current?.setPointer(null, 0)
    }
    const onClick = (event: MouseEvent) => {
      if (!overForm(event)) sceneRef.current?.select(event.clientX, event.clientY)
    }
    window.addEventListener('pointermove', onMove, { passive: true })
    document.addEventListener('pointerout', onLeave)
    window.addEventListener('click', onClick)
    return () => {
      window.removeEventListener('pointermove', onMove)
      document.removeEventListener('pointerout', onLeave)
      window.removeEventListener('click', onClick)
    }
  }, [mode])

  // The success sequence is timed by the clock, not by frames: a tab hidden
  // at the moment of sign-in gets no animation frames, and must still arrive.
  useEffect(() => {
    if (phase !== 'success') return
    if (mode !== 'live' || !motion) {
      settledRef.current()
      return
    }
    const timer = setTimeout(() => settledRef.current(), SUCCESS_MS)
    return () => clearTimeout(timer)
  }, [phase, mode, motion])

  return (
    <div className="graph" data-mode={mode} aria-hidden="true">
      <div className="graph-still" />
      {mode !== 'still' && <canvas ref={canvasRef} className="graph-canvas" />}

      {mode !== 'still' && (
        <div className="graph-labels">
          {LABELS.map(([anchor, key]) => (
            <span
              key={anchor}
              className="graph-label"
              data-anchor={anchor}
              ref={(el) => {
                if (el) anchorRefs.current[anchor] = el
                else delete anchorRefs.current[anchor]
              }}
            >
              {t(key)}
            </span>
          ))}
          <div ref={focusRef} className="graph-focus">
            {focus && (
              <>
                <span className="graph-focus-name">{focus.name}</span>
                <span className="graph-focus-kind">{t(`login.graph.kind.${focus.kind}`)}</span>
              </>
            )}
          </div>
        </div>
      )}

      {/* Says what the picture is: an illustration, generated in the
          browser. Nobody should read it as their estate's health. */}
      <p className="graph-status">
        <span className="graph-status-dot" />
        <span>{t('login.graph.status')}</span>
        <span className="graph-status-note">{t('login.graph.demo')}</span>
      </p>
    </div>
  )
}
