import { useId } from 'react'

import { Select } from './Select'
import type { SelectProps } from './Select'
import './Field.css'

/*
 * A dropdown with its name printed beside it.
 *
 * Every filter row in this console was written the same way:
 *
 *     <label className="log-field"><span>Level</span><select …/></label>
 *
 * which worked because a `<label>` names the form control inside it. The
 * console's own Select is a `<button role="combobox">`, and a label does not
 * name a button — so each of those rows would have lost its accessible name in
 * the move off the native control, silently, with nothing different on screen.
 *
 * The fix is one id and one `labelledBy`, which is three lines nobody would
 * write wrong once and twenty call sites would write wrong eventually. So it
 * is written here instead, and the pages ask for a labelled control rather
 * than for a label and a control.
 */

export interface SelectFieldProps extends Omit<SelectProps, 'labelledBy'> {
  /** The wrapper's own class, for a page that lays its filter row out. */
  className?: string
  /** `inline` is a filter bar: a small upright name beside the control.
   *  `stacked` is a form field: the name reads as a sentence above it, which
   *  is what every other control in the console's forms already does. */
  layout?: 'inline' | 'stacked'
}

export function SelectField({
  label,
  className = '',
  layout = 'inline',
  ...select
}: SelectFieldProps) {
  const id = useId()
  return (
    <div className={`field field-${layout} ${className}`.trim()}>
      <span className="field-label" id={id}>
        {label}
      </span>
      <Select {...select} label={label} labelledBy={id} />
    </div>
  )
}
