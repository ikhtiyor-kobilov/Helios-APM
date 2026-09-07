import { useEffect, useState } from 'react'

import { useI18n } from '../i18n/I18nProvider'
import './tour.css'

/*
 * The first-run tour.
 *
 * Four cards, shown once, dismissible at any point and never shown again. It
 * is not an anchored spotlight walking the reader around the interface: those
 * break the moment a panel is hidden by a permission or a missing pillar, and
 * half of this console's chrome is conditional. What a newcomer needs is the
 * shape of the product — the services list, the shared window, what an
 * investigated incident carries, where to connect the next thing — which is
 * four paragraphs.
 *
 * The "seen" flag is per browser, like the language: it belongs to the person
 * at the screen, and an operator who has been shown this on their laptop does
 * not need it again on the wall display.
 */

const STORAGE_KEY = 'helios.tour.seen'

const STEPS = ['services', 'window', 'incidents', 'setup'] as const

function alreadySeen(): boolean {
  try {
    return window.localStorage.getItem(STORAGE_KEY) === 'yes'
  } catch {
    // Storage disabled: show it, because a tour shown twice is a smaller cost
    // than one that never appears for anybody in a locked-down browser.
    return false
  }
}

export function Tour() {
  const { t } = useI18n()
  const [step, setStep] = useState(0)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    setOpen(!alreadySeen())
  }, [])

  function finish() {
    setOpen(false)
    try {
      window.localStorage.setItem(STORAGE_KEY, 'yes')
    } catch {
      // It will be offered again next time, which is the harmless direction.
    }
  }

  if (!open) return null
  const id = STEPS[step]!
  const last = step === STEPS.length - 1

  return (
    <div className="tour-backdrop">
      <div className="tour" role="dialog" aria-modal="true" aria-label={t('tour.title')}>
        <p className="tour__progress">
          {step + 1} / {STEPS.length}
        </p>
        <h2 className="tour__title">{t(`tour.step.${id}.title`)}</h2>
        <p className="tour__body">{t(`tour.step.${id}.body`)}</p>
        <div className="tour__actions">
          <button type="button" className="button" onClick={finish}>
            {t('tour.skip')}
          </button>
          <button
            type="button"
            className="button button-primary"
            onClick={() => (last ? finish() : setStep((current) => current + 1))}
          >
            {last ? t('tour.done') : t('tour.next')}
          </button>
        </div>
      </div>
    </div>
  )
}
