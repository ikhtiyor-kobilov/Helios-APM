/*
 * What the sky is doing where the operator is sitting.
 *
 * The mark beside the wordmark is the sun the product is named for, and it
 * was the sun at four in the morning too — which is the one hour somebody
 * looking at this console is most certainly not having a sunny day. So the
 * mark follows the reader's own clock: it is the sun while it is light out
 * and the moon while it is not, with the two hours on either side drawn in
 * the colours that hour actually has.
 *
 * Local hours rather than a real sunrise: the true one needs a latitude, and
 * asking the browser for a location — a permission prompt, on a console, to
 * decide the colour of a logo — costs far more than the half hour of error
 * it would save.
 */

export type SkyPhase = 'dawn' | 'day' | 'dusk' | 'night'

/* The hour each phase begins, in the reader's own time zone. Ordered, and
   read as such by both functions below. */
const BOUNDARIES: ReadonlyArray<{ hour: number; phase: SkyPhase }> = [
  { hour: 5, phase: 'dawn' },
  { hour: 7, phase: 'day' },
  { hour: 18, phase: 'dusk' },
  { hour: 20, phase: 'night' },
]

export function skyPhase(at: Date): SkyPhase {
  const hour = at.getHours() + at.getMinutes() / 60
  let phase: SkyPhase = 'night'
  for (const boundary of BOUNDARIES) {
    if (hour >= boundary.hour) phase = boundary.phase
  }
  return phase
}

/**
 * How long until the mark should be redrawn.
 *
 * A timer that sleeps until the next boundary rather than an interval that
 * wakes every minute to find nothing changed: the console is a tab people
 * leave open for a shift, and four redraws a day is the whole of the work.
 */
export function msUntilNextPhase(at: Date): number {
  for (const boundary of BOUNDARIES) {
    const edge = new Date(at)
    edge.setHours(boundary.hour, 0, 0, 0)
    /* Strictly after: standing exactly on a boundary means the phase that is
       starting has its whole span ahead of it, not a timer of zero. */
    if (edge.getTime() > at.getTime()) return edge.getTime() - at.getTime()
  }
  /* Past the last boundary of the day, so the next one is the first of
     tomorrow. setDate rather than adding 24 hours: on the two days a year the
     clocks move, tomorrow is 23 or 25 hours away. */
  const tomorrow = new Date(at)
  tomorrow.setDate(tomorrow.getDate() + 1)
  tomorrow.setHours(BOUNDARIES[0].hour, 0, 0, 0)
  return tomorrow.getTime() - at.getTime()
}
