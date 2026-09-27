import { useEffect, useRef, useState } from 'react'
import type { CSSProperties } from 'react'

import { sunFor, type Sun } from './geometry'
import { solarPalette } from './palette'
import { SUCCESS_MS, type SolarPhase } from './phase'
import type { SolarScene } from './scene'
import './solar.css'

/*
 * The sun behind the login form: the burning limb of a star much larger than
 * the window, rising from its right edge (or hanging over the top of a
 * phone), with coronal loops standing on its horizon.
 *
 * It is decoration, and it is built so that nothing about signing in depends
 * on it. The form sits beside it as ordinary HTML — password managers,
 * screen readers and autofill see exactly what they would without it — and
 * the backdrop degrades in steps rather than failing:
 *
 *   live   three.js scene, animated
 *   live   three.js scene, one still frame     (prefers-reduced-motion)
 *   still  CSS sun drawn from the tokens       (no WebGL2, no tokens, lost GPU)
 *
 * The CSS sun is always underneath, so the page never flashes empty while
 * the three.js chunk downloads; the canvas fades in over it once it draws.
 */

type Mode = 'still' | 'starting' | 'live'

interface Props {
  phase: SolarPhase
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

/** The CSS sun is placed by custom properties from the same sunFor() the
 *  shader uses: one rule, so the two cannot drift apart. */
function useSun(): Sun {
  const [sun, setSun] = useState(() => sunFor(window.innerWidth, window.innerHeight))
  useEffect(() => {
    const onResize = () => setSun(sunFor(window.innerWidth, window.innerHeight))
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])
  return sun
}

export function SolarBackdrop({ phase, pulse, onSettled }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const sceneRef = useRef<SolarScene | null>(null)
  const [mode, setMode] = useState<Mode>(() => (hasWebGL2() ? 'starting' : 'still'))
  // Read once: a preference flipped mid-sign-in is not worth a restart.
  const [motion] = useState(() => !prefersReducedMotion())
  const sun = useSun()

  const phaseRef = useRef(phase)
  const settledRef = useRef(onSettled)
  useEffect(() => {
    settledRef.current = onSettled
  }, [onSettled])

  // Start the scene. Once, on mount: everything later is a message to it.
  useEffect(() => {
    if (!hasWebGL2()) return
    const palette = solarPalette()
    if (!palette) {
      setMode('still')
      return
    }
    let cancelled = false
    let scene: SolarScene | null = null
    const stop = () => {
      scene?.dispose()
      scene = null
      sceneRef.current = null
    }
    import('./scene')
      .then(({ createSolarScene }) => {
        if (cancelled || !canvasRef.current) return
        scene = createSolarScene(canvasRef.current, palette, {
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
      // the CSS sun that is already on screen stays there.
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

  const place = {
    '--sun-x': `${sun.x}px`,
    '--sun-y': `${sun.y}px`,
    '--sun-r': `${sun.r}px`,
  } as CSSProperties

  return (
    <div className="solar" data-mode={mode} aria-hidden="true" style={place}>
      <div className="solar-still" />
      {mode !== 'still' && <canvas ref={canvasRef} className="solar-canvas" />}
    </div>
  )
}
