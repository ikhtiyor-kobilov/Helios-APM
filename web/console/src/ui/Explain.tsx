import { useEffect, useId, useRef, useState } from 'react'

import { useT } from '../i18n/I18nProvider'
import type { GlossaryTerm } from '../i18n/glossary'
import './explain.css'

/*
 * A term, explained where it is used.
 *
 * The console is full of words that are precise and unobvious — burn rate, p99,
 * evidence score — and the usual answer is a documentation page nobody opens
 * during an incident. This puts the sentence next to the number and the
 * paragraph one click away.
 *
 * It is a button, not a hover tooltip: hover explanations are unreachable from
 * a keyboard and invisible on a touch screen, and this is the one control on
 * the page whose whole purpose is to help somebody who is stuck.
 */

export function Explain({ term }: { term: GlossaryTerm }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const id = useId()
  const container = useRef<HTMLSpanElement>(null)

  useEffect(() => {
    if (!open) return
    const onDown = (event: MouseEvent) => {
      if (!container.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  return (
    <span className="explain" ref={container}>
      <button
        type="button"
        className="explain__button"
        aria-expanded={open}
        aria-controls={id}
        aria-label={`${t(`glossary.${term}.term`)}: ${t('common.learnMore')}`}
        onClick={() => setOpen((was) => !was)}
      >
        ?
      </button>
      {open && (
        <span className="explain__popover" id={id} role="note">
          <span className="explain__term">{t(`glossary.${term}.term`)}</span>
          <span className="explain__short">{t(`glossary.${term}.short`)}</span>
          <span className="explain__long">{t(`glossary.${term}.long`)}</span>
        </span>
      )}
    </span>
  )
}
