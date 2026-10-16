import { useEffect, useRef, useState } from 'react'

import { warpPalette } from './palette'
import { SUCCESS_MS, type WarpPhase } from './motion'
import type { WarpScene } from './scene'
import './warp.css'

/*
 * The warp tunnel behind the login form: rings of light, a panelled wall
 * and stars streaming past, travelling towards a bright far end that sits
 * behind the form.
 *
 * It is decoration, and it is built so that nothing about signing in depends
 * on it. The form sits over it as ordinary HTML — password managers, screen
 * readers and autofill see exactly what they would without it — and the
 * backdrop degrades in steps rather than failing:
 *
 *   live   WebGL2 shader, animated
 *   live   WebGL2 shader, one still frame       (prefers-reduced-motion)
 *   still  CSS tunnel drawn from the tokens      (no WebGL2, no tokens, lost GPU)
 *
 * The CSS tunnel is always underneath, so the page never flashes empty while
 * the scene's chunk downloads; the canvas fades in over it once it draws.
 */

type Mode = 'still' | 'starting' | 'live'

interface Props {
  phase: WarpPhase
  /** Incremented once per keystroke. A counter rather than a callback, so the
   *  parent stays declarative and never holds the scene. */
  pulse: number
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

export function WarpBackdrop({ phase, pulse, onSettled }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const sceneRef = useRef<WarpScene | null>(null)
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
    const palette = warpPalette()
    if (!palette) {
      setMode('still')
      return
    }
    let cancelled = false
    let scene: WarpScene | null = null
    const stop = () => {
      scene?.dispose()
      scene = null
      sceneRef.current = null
    }
    import('./scene')
      .then(({ createWarpScene }) => {
        if (cancelled || !canvasRef.current) return
        scene = createWarpScene(canvasRef.current, palette, {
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
      // A failed chunk download, a refused context and a shader the driver
      // will not compile all end the same way: the CSS tunnel stays.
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

  // The tunnel bends towards a mouse only: on touch, the "pointer" is a
  // finger that has just tapped a field, and a tunnel lurching towards it is
  // noise.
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
    <div className="warp" data-mode={mode} aria-hidden="true">
      <div className="warp-still" />
      {mode !== 'still' && <canvas ref={canvasRef} className="warp-canvas" />}
    </div>
  )
}
