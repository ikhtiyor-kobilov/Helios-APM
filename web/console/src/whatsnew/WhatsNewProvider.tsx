import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import { useAuth } from '../auth/AuthProvider'
import { getWhatsNewSeen, markWhatsNewSeen } from '../lib/api'
import { WHATS_NEW } from './entries'
import type { WhatsNewEntry } from './entries'

/*
 * What this person has not been told yet.
 *
 * The bell, the card and the page all read this one answer, so dismissing the
 * card puts the bell out without either knowing about the other.
 *
 * The mark is on the server, unlike the tour's flag: the tour teaches a person
 * at a screen, but news is told to a person once, whichever browser they open
 * next. If it cannot be read, nothing is announced. A console that says nothing
 * new costs less than one that repeats itself at every failed request.
 */

interface WhatsNewState {
  /** Everything this reader may see, newest first. */
  entries: readonly WhatsNewEntry[]
  /** The part of `entries` still to be told, newest first. */
  unseen: readonly WhatsNewEntry[]
  /** Whether an entry arrived since this reader last opened the console. It
   *  stays true for the whole visit, so the page can still mark what is new
   *  after opening it has put the bell out. */
  isNew: (entry: WhatsNewEntry) => boolean
  markAllSeen: () => void
}

const NEWEST = Math.max(0, ...WHATS_NEW.map((entry) => entry.id))

const QUIET: WhatsNewState = {
  entries: WHATS_NEW,
  unseen: [],
  isNew: () => false,
  markAllSeen: () => {},
}

const WhatsNewContext = createContext<WhatsNewState>(QUIET)

function saveMark(seen: number) {
  // Not surfaced: the reader asked for nothing. The worst this does is tell
  // them the same news at their next visit.
  markWhatsNewSeen(seen).catch((error: unknown) => {
    console.warn('helios: could not record what has been seen', error)
  })
}

export function WhatsNewProvider({ children }: { children: ReactNode }) {
  const { principal, can } = useAuth()
  // A key, or an instance running without authentication, has nowhere to keep
  // a mark and the API would refuse to look for one. Read with care all the
  // way down: this is a courtesy, and it must never be what breaks the shell.
  const person = principal?.user?.kind === 'user' ? principal.user.id : 0
  const [mark, setMark] = useState<{ arrived: number; seen: number } | null>(null)

  useEffect(() => {
    if (!person) return
    const controller = new AbortController()
    getWhatsNewSeen(controller.signal)
      .then(({ seen }) => {
        if (seen === null) {
          // Their first visit: none of this history is news to somebody who
          // has only now arrived, so all of it is seen before it is shown.
          setMark({ arrived: NEWEST, seen: NEWEST })
          saveMark(NEWEST)
        } else {
          setMark({ arrived: seen, seen })
        }
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        console.warn('helios: could not read what has been seen', error)
      })
    return () => controller.abort()
  }, [person])

  const markAllSeen = useCallback(() => {
    if (!mark || mark.seen >= NEWEST) return
    setMark({ ...mark, seen: NEWEST })
    saveMark(NEWEST)
  }, [mark])

  const value = useMemo<WhatsNewState>(() => {
    const entries = WHATS_NEW.filter((entry) => !entry.requires || can(entry.requires))
    return {
      entries,
      unseen: mark ? entries.filter((entry) => entry.id > mark.seen) : [],
      isNew: (entry) => (mark ? entry.id > mark.arrived : false),
      markAllSeen,
    }
  }, [can, mark, markAllSeen])

  return <WhatsNewContext.Provider value={value}>{children}</WhatsNewContext.Provider>
}

export function useWhatsNew(): WhatsNewState {
  return useContext(WhatsNewContext)
}
