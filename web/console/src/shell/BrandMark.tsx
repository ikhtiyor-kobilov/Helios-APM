import { useEffect, useId, useState } from 'react'

import { msUntilNextPhase, skyPhase, type SkyPhase } from './sky'
import './brand.css'

/**
 * The phase the reader's own sky is in, kept current without a reload.
 *
 * A timer that sleeps until the next boundary rather than a poll: four
 * redraws a day is the whole of the work, and a console is a tab people
 * leave open for a shift.
 *
 * It also re-reads the clock whenever the tab comes back, because a timer
 * armed for six hours on a laptop that is then shut does not fire while the
 * machine is asleep — without this the mark would still be the moon at nine
 * the next morning.
 */
function useSkyPhase(): SkyPhase {
  const [phase, setPhase] = useState<SkyPhase>(() => skyPhase(new Date()))

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const sync = () => {
      const now = new Date()
      setPhase(skyPhase(now))
      clearTimeout(timer)
      timer = setTimeout(sync, msUntilNextPhase(now))
    }
    sync()
    document.addEventListener('visibilitychange', sync)
    window.addEventListener('focus', sync)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', sync)
      window.removeEventListener('focus', sync)
    }
  }, [])

  return phase
}

/*
 * The logo is a sun, and at four in the morning that was a lie.
 *
 * HELIOS is named for the sun and the mark beside the wordmark has always
 * been one — including through the night shift, which is the one stretch
 * where nobody reading this console is having a sunny day. So the mark keeps
 * the reader's own hours: the sun while it is light out, the moon while it is
 * not, and dawn and dusk drawn in the colours those hours actually have.
 *
 * It is decoration, so it stays out of the accessibility tree: the link
 * around it already says where it goes, and "sun" announced before the word
 * HELIOS tells a screen reader reader nothing they wanted.
 */
/*
 * The tab carries the same logo at a sixteenth of the size.
 *
 * A row of pinned tabs shining at two in the morning is most of what this
 * change is about, and the tab icon is a static file the browser fetched
 * before any of this ran — so the one thing that can follow the clock is the
 * link element pointing at it. Nothing is created if the document has no
 * icon link: an embedder that chose not to have one did not ask us for one.
 */
function useFavicon(phase: SkyPhase) {
  useEffect(() => {
    const link = document.querySelector<HTMLLinkElement>('link[rel~="icon"]')
    if (!link) return
    link.setAttribute('href', phase === 'night' ? '/favicon-night.svg' : '/favicon.svg')
  }, [phase])
}

export function BrandMark() {
  const phase = useSkyPhase()
  useFavicon(phase)
  /* The crescent is a circle with a second circle bitten out of it, and a
     mask needs an id. useId because a mark that is drawn twice — the shell
     and a test that rendered it again — must not have two masks answering to
     the same name. */
  const maskID = useId()
  const night = phase === 'night'

  return (
    <span className="brand-mark" data-phase={phase} aria-hidden="true">
      <svg viewBox="0 0 16 16">
        {night ? (
          <g data-body="moon">
            <mask id={maskID}>
              <rect width="16" height="16" fill="black" />
              <circle cx="8" cy="8" r="5.6" fill="white" />
              {/* Offset up and to the right, so the crescent opens the way a
                  waxing moon does rather than reading as a bitten disc. */}
              <circle cx="11.4" cy="5.4" r="5.1" fill="black" />
            </mask>
            <circle cx="8" cy="8" r="5.6" mask={`url(#${maskID})`} />
          </g>
        ) : (
          <g data-body="sun">
            <circle cx="8" cy="8" r="3.6" />
            <g className="brand-rays">
              <path d="M8 0.8v1.8M8 13.4v1.8M0.8 8h1.8M13.4 8h1.8" />
              <path d="M2.9 2.9l1.3 1.3M11.8 11.8l1.3 1.3M13.1 2.9l-1.3 1.3M4.2 11.8l-1.3 1.3" />
            </g>
          </g>
        )}
      </svg>
    </span>
  )
}
