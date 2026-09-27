import { useEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'

import { eclipsePalette } from './palette'
import { SUCCESS_MS, type EclipsePhase } from './phase'
import type { EclipseScene, Moon } from './scene'
import './eclipse.css'

/*
 * The eclipse behind the login card: the card is the moon, and a corona of
 * spans falling into the sun burns round it.
 *
 * It is decoration, and it is built so that nothing about signing in depends
 * on it. The form sits over it as ordinary HTML — password managers, screen
 * readers and autofill see exactly what they saw before — and the backdrop
 * degrades in steps rather than failing:
 *
 *   live   three.js scene, animated
 *   live   three.js scene, one still frame     (prefers-reduced-motion)
 *   still  CSS corona drawn from the tokens     (no WebGL2, no tokens, lost GPU)
 *
 * The CSS corona is always underneath, so the page never flashes empty while
 * the three.js chunk downloads; the canvas fades in over it once it draws.
 */

type Mode = 'still' | 'starting' | 'live'

interface Props {
  phase: EclipsePhase
  /** Incremented once per keystroke. A counter rather than a callback, so the
   *  parent stays declarative and never holds the scene. */
  pulse: number
  /** The element the moon sits behind — the login card. */
  moonRef: RefObject<HTMLElement | null>
  /** Called once the success sequence has played (or at once, when there is
   *  none to play). The parent navigates here. */
  onSettled: () => void
}

function hasWebGL2(): boolean {
  return typeof window !== 'undefined' && 'WebGL2RenderingContext' in window
}

function prefersReducedMotion(): boolean {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
}

/** The moon for a card: centred on it, large enough to clear its corners, and
 *  never so large on a phone that the corona is pushed off the screen. */
export function moonFor(rect: Pick<DOMRect, 'left' | 'top' | 'width' | 'height'>, vw: number, vh: number): Moon | null {
  if (rect.width <= 0 || rect.height <= 0) return null
  const halfDiagonal = Math.hypot(rect.width, rect.height) / 2
  return {
    x: rect.left + rect.width / 2,
    y: rect.top + rect.height / 2,
    r: Math.min(halfDiagonal * 1.08, Math.min(vw, vh) * 0.62),
  }
}

export function EclipseBackdrop({ phase, pulse, moonRef, onSettled }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const sceneRef = useRef<EclipseScene | null>(null)
  const [mode, setMode] = useState<Mode>(() => (hasWebGL2() ? 'starting' : 'still'))
  // Read once: a preference flipped mid-sign-in is not worth a restart.
  const [motion] = useState(() => !prefersReducedMotion())

  const phaseRef = useRef(phase)
  const settledRef = useRef(onSettled)
  useEffect(() => {
    settledRef.current = onSettled
  }, [onSettled])

  // Start the scene. Once, on mount: everything later is a message to it.
  useEffect(() => {
    if (!hasWebGL2()) return
    const palette = eclipsePalette()
    if (!palette) {
      setMode('still')
      return
    }
    let cancelled = false
    let scene: EclipseScene | null = null
    const stop = () => {
      scene?.dispose()
      scene = null
      sceneRef.current = null
    }
    import('./scene')
      .then(({ createEclipseScene }) => {
        if (cancelled || !canvasRef.current) return
        scene = createEclipseScene(canvasRef.current, palette, {
          animate: motion,
          onLost: () => {
            stop()
            setMode('still')
          },
        })
        sceneRef.current = scene
        scene.setPhase(phaseRef.current)
        setMode('live')
      })
      // A failed chunk download and a refused WebGL context end the same way:
      // the CSS corona that is already on screen stays there.
      .catch(() => {
        if (!cancelled) setMode('still')
      })
    return () => {
      cancelled = true
      stop()
    }
  }, [motion])

  useEffect(() => {
    phaseRef.current = phase
    sceneRef.current?.setPhase(phase)
  }, [phase])

  useEffect(() => {
    if (pulse > 0) sceneRef.current?.pulse()
  }, [pulse])

  // Keep the moon behind the card. The card changes height when an error
  // appears and moves when a short window scrolls, so both are watched.
  useEffect(() => {
    if (mode !== 'live') return
    const card = moonRef.current
    const measure = () => {
      if (!card) return
      const moon = moonFor(card.getBoundingClientRect(), window.innerWidth, window.innerHeight)
      if (moon) sceneRef.current?.setMoon(moon)
    }
    measure()
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure)
    if (card) observer?.observe(card)
    window.addEventListener('resize', measure)
    window.addEventListener('scroll', measure, { passive: true })
    return () => {
      observer?.disconnect()
      window.removeEventListener('resize', measure)
      window.removeEventListener('scroll', measure)
    }
  }, [mode, moonRef])

  // Parallax from a mouse only: on touch, the "pointer" is a finger that has
  // just tapped a field, and a sky lurching towards it is noise.
  useEffect(() => {
    if (mode !== 'live' || !motion) return
    const onMove = (event: PointerEvent) => {
      if (event.pointerType !== 'mouse') return
      sceneRef.current?.setPointer(
        (event.clientX / window.innerWidth) * 2 - 1,
        (event.clientY / window.innerHeight) * 2 - 1,
      )
    }
    window.addEventListener('pointermove', onMove, { passive: true })
    return () => window.removeEventListener('pointermove', onMove)
  }, [mode, motion])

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
    <div className="eclipse" data-mode={mode} aria-hidden="true">
      <div className="eclipse-still" />
      {mode !== 'still' && <canvas ref={canvasRef} className="eclipse-canvas" />}
    </div>
  )
}
