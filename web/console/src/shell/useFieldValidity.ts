import { useEffect } from 'react'

/*
 * The forms here validate with the browser's own constraints — required,
 * type="url", min — which say so only on submit, only for the first bad
 * field, in a bubble that is gone a second later. global.css already paints
 * a failing field red (:user-invalid), but a screen reader was told nothing.
 * This marks every failing field `aria-invalid` ("invalid entry") the moment
 * the reader leaves it, and takes the mark away on the keystroke that fixes it.
 *
 * Only a field the reader has typed in is judged on leaving it: tabbing past
 * an empty required field is not a mistake yet. A submit judges them all.
 * One document listener instead of a hook in every form; no form sets
 * aria-invalid itself, so React never fights over the attribute.
 *
 * shortcut: the message text is the browser's bubble on submit, in the
 * browser's language; a per-field message under each input needs the form
 * fields as components.
 */

type Field = HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement

function asField(target: EventTarget | null): Field | null {
  return target instanceof HTMLInputElement || target instanceof HTMLSelectElement || target instanceof HTMLTextAreaElement
    ? target
    : null
}

export function useFieldValidity() {
  useEffect(() => {
    const edited = new WeakSet<Field>()
    const mark = (field: Field) => field.setAttribute('aria-invalid', 'true')

    const typed = (event: Event) => {
      const field = asField(event.target)
      if (!field) return
      edited.add(field)
      if (field.validity.valid) field.removeAttribute('aria-invalid')
    }
    const left = (event: Event) => {
      const field = asField(event.target)
      if (field && edited.has(field) && field.willValidate && !field.validity.valid) mark(field)
    }
    // Fired for each failing field when a submit is refused.
    const refused = (event: Event) => {
      const field = asField(event.target)
      if (field) mark(field)
    }

    document.addEventListener('input', typed, true)
    document.addEventListener('focusout', left, true)
    document.addEventListener('invalid', refused, true)
    return () => {
      document.removeEventListener('input', typed, true)
      document.removeEventListener('focusout', left, true)
      document.removeEventListener('invalid', refused, true)
    }
  }, [])
}
