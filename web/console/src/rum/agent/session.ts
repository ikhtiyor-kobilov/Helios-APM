import { randomHex } from './otlp'

/*
 * A session is one person's visit: it ends after 30 minutes without activity,
 * or after 4 hours whatever happens, as a classic APM and the OpenTelemetry
 * mobile SDKs end theirs. It lives in localStorage so the tabs of one visit
 * share it, and whether it is sampled is decided once, when it starts: a
 * sampled session is reported whole, an unsampled one not at all.
 */

const KEY = 'helios_rum_session'
export const IDLE_MS = 30 * 60 * 1000
const MAX_MS = 4 * 60 * 60 * 1000

export interface Session {
  id: string
  start: number
  last: number
  sampled: boolean
  user?: string
}

function read(): Session | undefined {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return undefined
    const s = JSON.parse(raw) as Session
    if (typeof s.id !== 'string' || typeof s.start !== 'number' || typeof s.last !== 'number') return undefined
    return s
  } catch {
    return undefined
  }
}

function write(s: Session): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(s))
  } catch {
    // Storage refused (private mode, quota): the session lives for this page.
  }
}

export class Sessions {
  private current: Session | undefined
  private started = false

  constructor(
    private readonly sampleRate: number,
    private readonly now: () => number = Date.now,
  ) {}

  /** The session to report under, touched; a new one when the old one ended. */
  touch(): Session {
    const now = this.now()
    let s = this.current ?? read()
    if (!s || now - s.last > IDLE_MS || now - s.start > MAX_MS) {
      s = { id: randomHex(16), start: now, last: now, sampled: Math.random() < this.sampleRate }
      this.started = true
    }
    s.last = now
    this.current = s
    write(s)
    return s
  }

  /** True once after a new session began, so the agent can say so. */
  takeStarted(): boolean {
    const was = this.started
    this.started = false
    return was
  }

  setUser(user: string | undefined): void {
    const s = this.touch()
    s.user = user || undefined
    write(s)
  }
}
