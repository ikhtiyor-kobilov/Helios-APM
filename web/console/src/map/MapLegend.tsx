import { useEffect, useId, useRef, useState } from 'react'

import { HEALTH_KEY, HEALTH_VAR } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import type { Health } from '../lib/health'
import { TechBadge } from './TechBadge'
import type { EntityShape } from './technology'

/*
 * What the picture means, one click away.
 *
 * The legend used to be a permanent box in the top-left corner of the canvas,
 * with a second box of filters in the top-right and a third of controls at the
 * bottom. Three panels floating over a drawing is a lot of furniture around a
 * drawing, and the two at the top actually collided: the breakpoint that was
 * meant to separate them measured the viewport, while the thing that runs out
 * of room is the stage — which is the viewport minus the detail panel beside
 * it. At 1440 the legend ran under the filters.
 *
 * So it is a button in the one toolbar now. Five colours, a sentence about
 * size and width, and a sentence about the two marks: read once, then never
 * again, which is exactly what a popover is for and exactly what a permanent
 * panel over the picture is not.
 */

const LEGEND: Health[] = ['ok', 'warn', 'error', 'critical', 'idle']

/* The five silhouettes, in the order somebody meets them: the thing that runs
   code, then the three kinds of thing it talks to, then the edge of the
   estate. Each one is drawn by the same component the canvas draws, so the
   legend cannot end up explaining a shape the map no longer uses. */
const SHAPES: { shape: EntityShape; key: string }[] = [
  { shape: 'service', key: 'map.legend.shape.service' },
  { shape: 'database', key: 'map.legend.shape.database' },
  { shape: 'cache', key: 'map.legend.shape.cache' },
  { shape: 'queue', key: 'map.legend.shape.queue' },
  { shape: 'external', key: 'map.legend.shape.external' },
]

export function MapLegend() {
  const t = useT()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const panelID = useId()

  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: PointerEvent) => {
      if (rootRef.current?.contains(event.target as Node)) return
      setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      // Stopped here: the map's own Escape clears the selection, and closing a
      // popover should not also throw away the node somebody had selected.
      event.stopPropagation()
      event.preventDefault()
      setOpen(false)
      triggerRef.current?.focus()
    }
    document.addEventListener('pointerdown', onPointerDown, true)
    document.addEventListener('keydown', onKey, true)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      document.removeEventListener('keydown', onKey, true)
    }
  }, [open])

  return (
    <div className="map-legend" ref={rootRef}>
      <button
        ref={triggerRef}
        type="button"
        className="button"
        aria-expanded={open}
        aria-controls={open ? panelID : undefined}
        onClick={() => setOpen((was) => !was)}
      >
        {t('map.legend')}
      </button>

      {open && (
        <div className="map-legend-panel" id={panelID} role="note">
          <p className="map-legend-title">{t('map.legend.health')}</p>
          <ul className="map-legend-list">
            {LEGEND.map((health) => (
              <li key={health}>
                <i className="legend-swatch" style={{ background: HEALTH_VAR[health] }} />
                {t(HEALTH_KEY[health])}
              </li>
            ))}
          </ul>
          <p className="map-legend-title">{t('map.legend.shapes')}</p>
          <ul className="map-legend-list map-legend-shapes">
            {SHAPES.map(({ shape, key }) => (
              <li key={shape}>
                <TechBadge
                  tech={{ id: shape, label: t(key), mono: '', shape, accent: 'var(--fg-muted)' }}
                  size={15}
                />
                {t(key)}
              </li>
            ))}
          </ul>

          <p className="map-legend-note">{t('map.legend.note')}</p>
          <p className="map-legend-note">{t('map.legend.marks')}</p>
          <p className="map-legend-note">{t('map.hint')}</p>
        </div>
      )}
    </div>
  )
}
