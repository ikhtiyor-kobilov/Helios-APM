import { TIME_OFFSETS, cursorAt } from './investigation'
import { formatClock } from '../lib/format'

/*
 * The time machine.
 *
 * Six buttons over the incident's own start. It is not a date picker: the
 * questions asked during a review are "what did it look like five minutes
 * before" and "what did it look like fifteen minutes in", and both are one
 * click here. The cursor is shared — the timeline dims past it and the
 * evidence beside it is read at it — so the whole page moves together.
 */

export interface TimeMachineProps {
  start: string
  offset: number
  onOffset: (minutes: number) => void
}

export function TimeMachine({ start, offset, onOffset }: TimeMachineProps) {
  return (
    <div className="time-machine">
      <span className="time-machine-label">Time machine</span>
      <div className="time-machine-buttons" role="group" aria-label="Time machine">
        {TIME_OFFSETS.map((minutes) => (
          <button
            key={minutes}
            type="button"
            className={minutes === offset ? 'time-chip time-chip-active' : 'time-chip'}
            aria-pressed={minutes === offset}
            title={formatClock(cursorAt(start, minutes))}
            onClick={() => onOffset(minutes)}
          >
            {labelFor(minutes)}
          </button>
        ))}
      </div>
      <span className="time-machine-cursor">at {formatClock(cursorAt(start, offset))}</span>
    </div>
  )
}

/** Zero is the incident itself and is named, not written as "+0": the moment
 *  everything is measured against deserves a word. */
function labelFor(minutes: number): string {
  if (minutes === 0) return 'incident'
  return minutes < 0 ? `${minutes}m` : `+${minutes}m`
}
