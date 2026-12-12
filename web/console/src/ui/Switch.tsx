import { useId } from 'react'

import './Switch.css'

/*
 * An on/off setting that takes effect at once.
 *
 * A checkbox says "this will be sent with the form"; a switch says "this is
 * already so". The account page and the admin pages save each setting as it
 * changes, so their toggles are switches, and a screen reader hears
 * "switch, on" rather than "checkbox, checked" (WAI-ARIA switch pattern).
 * The label is part of the button, so the whole row is the hit area.
 */

export function Switch({
  label,
  hint,
  checked,
  onChange,
  disabled = false,
}: {
  label: string
  hint?: string
  checked: boolean
  onChange: (next: boolean) => void
  disabled?: boolean
}) {
  const hintId = useId()
  return (
    <button
      type="button"
      role="switch"
      className="switch"
      aria-checked={checked}
      aria-describedby={hint ? hintId : undefined}
      disabled={disabled}
      onClick={() => onChange(!checked)}
    >
      <span className="switch-track" aria-hidden="true">
        <span className="switch-thumb" />
      </span>
      <span className="switch-text">
        <span className="switch-label">{label}</span>
        {hint && (
          <span className="switch-hint" id={hintId}>
            {hint}
          </span>
        )}
      </span>
    </button>
  )
}
