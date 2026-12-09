import { useCallback, useId, useRef } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { useSearchParams } from 'react-router'

import './Sections.css'

/*
 * A page split into sections, one on screen at a time.
 *
 * The application and service pages grew one panel at a time into a column
 * that took three or four screens to read, and the panel somebody came for
 * was usually below the fold. A classic APM answers the same pages with a row of
 * tabs over a dashboard that fits the window, and so does this: the first
 * section is the dashboard, the rest are one question each.
 *
 * The section lives in ?tab= beside the window and the application, so a
 * pasted link opens on the section it was copied from and back returns to it.
 * The first section carries no parameter, and a name no section has (an old
 * link, a section this principal cannot see) is read as the first.
 *
 * Only the open section is mounted, so a section's reads happen when it is
 * opened and not on every visit to the page.
 */

export interface Section {
  id: string
  label: string
  /** A number beside the label: how many rows the section holds. */
  count?: number
  content: ReactNode
}

export function Sections({ sections, label }: { sections: Section[]; label: string }) {
  const [params, setParams] = useSearchParams()
  const base = useId()
  const tabs = useRef<(HTMLButtonElement | null)[]>([])
  const asked = params.get('tab')
  const active = sections.find((section) => section.id === asked) ?? sections[0]

  const open = useCallback(
    (id: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (id === sections[0]?.id) next.delete('tab')
          else next.set('tab', id)
          return next
        },
        { replace: true },
      ),
    [setParams, sections],
  )

  // Arrow keys move along the row, as the WAI-ARIA tabs pattern promises.
  const onKey = (event: KeyboardEvent, index: number) => {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    event.preventDefault()
    const next = (index + step + sections.length) % sections.length
    open(sections[next].id)
    tabs.current[next]?.focus()
  }

  if (!active) return null
  return (
    <>
      <div className="section-tabs" role="tablist" aria-label={label}>
        {sections.map((section, index) => {
          const selected = section.id === active.id
          return (
            <button
              key={section.id}
              ref={(element) => {
                tabs.current[index] = element
              }}
              id={`${base}-${section.id}`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${base}-panel`}
              tabIndex={selected ? 0 : -1}
              className={selected ? 'section-tab is-active' : 'section-tab'}
              onClick={() => open(section.id)}
              onKeyDown={(event) => onKey(event, index)}
            >
              {section.label}
              {section.count !== undefined && section.count > 0 && <span className="section-tab-count num">{section.count}</span>}
            </button>
          )
        })}
      </div>
      <div className="section-panel" role="tabpanel" id={`${base}-panel`} aria-labelledby={`${base}-${active.id}`}>
        {active.content}
      </div>
    </>
  )
}
