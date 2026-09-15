import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { SelectField } from './Field'

const options = [
  { value: 'warn', label: 'Warning' },
  { value: 'error', label: 'Error' },
]

describe('SelectField', () => {
  /*
   * The bug this exists to stop.
   *
   * Every filter row in the console was written as
   * `<label><span>Level</span><select/></label>`, and the migration off the
   * native control turns that `<select>` into a `<button>`. A `<label>` does
   * not name a button — it names form controls — so each of those rows would
   * have quietly lost its accessible name, and nothing in jsdom or in a
   * browser would have looked any different.
   */
  it('gives the control the name printed beside it', () => {
    render(<SelectField label="Level" value="warn" options={options} onChange={() => {}} />)
    expect(screen.getByRole('combobox', { name: 'Level' })).toBeInTheDocument()
  })

  it('names it once, not twice', () => {
    render(<SelectField label="Level" value="warn" options={options} onChange={() => {}} />)
    const trigger = screen.getByRole('combobox')
    expect(trigger).toHaveAttribute('aria-labelledby')
    expect(trigger).not.toHaveAttribute('aria-label')
  })

  it('prints the label where the eye expects it', () => {
    render(<SelectField label="Level" value="warn" options={options} onChange={() => {}} />)
    expect(screen.getByText('Level')).toBeInTheDocument()
  })

  it('passes the pick through', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<SelectField label="Level" value="warn" options={options} onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.click(screen.getByRole('option', { name: 'Error' }))
    expect(onChange).toHaveBeenCalledWith('error')
  })

  it('keeps the class the page styles the row with', () => {
    const { container } = render(
      <SelectField className="log-field" label="Level" value="warn" options={options} onChange={() => {}} />,
    )
    expect(container.querySelector('.field.log-field')).not.toBeNull()
  })

  // Two of these on one page must not share an id, or the second label names
  // the first control.
  it('is safe to render more than once', () => {
    render(
      <>
        <SelectField label="Level" value="warn" options={options} onChange={() => {}} />
        <SelectField label="Service" value="warn" options={options} onChange={() => {}} />
      </>,
    )
    const [first, second] = screen.getAllByRole('combobox')
    expect(first.getAttribute('aria-labelledby')).not.toBe(second.getAttribute('aria-labelledby'))
    expect(first).toHaveAccessibleName('Level')
    expect(second).toHaveAccessibleName('Service')
  })
})

describe('SelectField layout', () => {
  it('stands the label above the control in a form', () => {
    const { container } = render(
      <SelectField layout="stacked" label="Severity" value="warn" options={options} onChange={() => {}} />,
    )
    expect(container.querySelector('.field-stacked')).not.toBeNull()
    expect(screen.getByRole('combobox', { name: 'Severity' })).toBeInTheDocument()
  })

  it('sits it beside the control in a filter row', () => {
    const { container } = render(
      <SelectField label="Level" value="warn" options={options} onChange={() => {}} />,
    )
    expect(container.querySelector('.field-inline')).not.toBeNull()
  })
})
