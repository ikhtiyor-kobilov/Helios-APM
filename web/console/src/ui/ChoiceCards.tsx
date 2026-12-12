import { useId } from 'react'
import type { ReactNode } from 'react'

import './ChoiceCards.css'

/*
 * One of a few, each shown as what it would look like.
 *
 * A theme or a density chosen from a dropdown is chosen blind: "Compact"
 * means nothing until it has been tried. Each card carries a small drawing
 * of the console in that choice, so the choice is made by looking.
 *
 * Underneath it is a radio group — real inputs, so arrow keys move between
 * the cards and a screen reader hears "radio, 2 of 3" — with the drawing and
 * the name as the label.
 */

export interface Choice {
  value: string
  label: string
  hint?: string
  preview?: ReactNode
}

export function ChoiceCards({
  legend,
  value,
  choices,
  onChange,
}: {
  legend: string
  value: string
  choices: Choice[]
  onChange: (value: string) => void
}) {
  const name = useId()
  return (
    <fieldset className="choice-cards">
      <legend className="field-label">{legend}</legend>
      <div className="choice-cards-row">
        {choices.map((choice) => (
          <label key={choice.value} className="choice-card">
            <input
              type="radio"
              name={name}
              value={choice.value}
              checked={value === choice.value}
              onChange={() => onChange(choice.value)}
            />
            {choice.preview && (
              <span className="choice-preview" aria-hidden="true">
                {choice.preview}
              </span>
            )}
            <span className="choice-label">{choice.label}</span>
            {choice.hint && <span className="choice-hint">{choice.hint}</span>}
          </label>
        ))}
      </div>
    </fieldset>
  )
}
