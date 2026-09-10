import { useState } from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { Select } from './Select'
import type { SelectOption } from './Select'

const options: SelectOption[] = [
  { value: '', label: 'All environments' },
  { value: 'production', label: 'production', hint: '12 services' },
  { value: 'staging', label: 'staging' },
  { value: 'sandbox', label: 'sandbox', disabled: true },
]

function Harness({ onChange }: { onChange?: (value: string) => void }) {
  const [value, setValue] = useState('production')
  return (
    <Select
      label="Environment"
      value={value}
      options={options}
      onChange={(next) => {
        setValue(next)
        onChange?.(next)
      }}
    />
  )
}

function listbox() {
  return screen.queryByRole('listbox')
}

describe('Select', () => {
  it('shows the label of the selected value, not the value', () => {
    render(<Harness />)
    expect(screen.getByRole('combobox')).toHaveTextContent('production')
    expect(listbox()).toBeNull()
  })

  it('opens on click and lists every option', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    await user.click(screen.getByRole('combobox'))
    expect(listbox()).not.toBeNull()
    expect(screen.getAllByRole('option')).toHaveLength(4)
  })

  it('marks exactly one option as selected', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    await user.click(screen.getByRole('combobox'))
    const selected = screen.getAllByRole('option').filter((o) => o.getAttribute('aria-selected') === 'true')
    expect(selected).toHaveLength(1)
    expect(selected[0]).toHaveTextContent('production')
  })

  it('reports the chosen value and closes', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.click(screen.getByRole('option', { name: /staging/ }))
    expect(onChange).toHaveBeenCalledWith('staging')
    expect(listbox()).toBeNull()
    expect(screen.getByRole('combobox')).toHaveTextContent('staging')
  })

  it('never reports a disabled option', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.click(screen.getByRole('option', { name: /sandbox/ }))
    expect(onChange).not.toHaveBeenCalled()
    expect(listbox()).not.toBeNull()
  })

  it('opens with the keyboard and moves with the arrows', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    screen.getByRole('combobox').focus()
    await user.keyboard('{ArrowDown}')
    expect(listbox()).not.toBeNull()
    // Opens on the current value; one step down is staging, and sandbox below
    // it is disabled, so a second step must not land on it.
    await user.keyboard('{ArrowDown}{Enter}')
    expect(onChange).toHaveBeenCalledWith('staging')
  })

  it('skips disabled options when arrowing', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    screen.getByRole('combobox').focus()
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{Enter}')
    // production -> staging -> (sandbox disabled, nothing past it) -> staging
    expect(onChange).toHaveBeenCalledWith('staging')
  })

  it('closes on Escape without changing anything', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.keyboard('{ArrowDown}{Escape}')
    expect(listbox()).toBeNull()
    expect(onChange).not.toHaveBeenCalled()
    expect(screen.getByRole('combobox')).toHaveTextContent('production')
  })

  it('closes when the focus leaves it', async () => {
    const user = userEvent.setup()
    render(
      <>
        <Harness />
        <button type="button">elsewhere</button>
      </>,
    )
    await user.click(screen.getByRole('combobox'))
    expect(listbox()).not.toBeNull()
    await user.click(screen.getByRole('button', { name: 'elsewhere' }))
    expect(listbox()).toBeNull()
  })

  // The topbar's control row scrolls sideways on a narrow screen, which makes
  // it a clipping box in both axes: an absolutely positioned popup inside it
  // was cut down to the height of the row and its options could not be
  // reached. The list has to leave the box it is triggered from.
  it('escapes an ancestor that clips its overflow', async () => {
    const user = userEvent.setup()
    render(
      <div data-testid="scroller" style={{ overflowX: 'auto', height: 28 }}>
        <Harness />
      </div>,
    )
    await user.click(screen.getByRole('combobox'))
    const list = listbox()
    expect(list).not.toBeNull()
    expect(screen.getByTestId('scroller').contains(list)).toBe(false)
    expect(list!.parentElement).toBe(document.body)
  })

  it('jumps to an option by typing its first letters', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.keyboard('st')
    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledWith('staging')
  })

  it('is announced as a combobox tied to its label and its list', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    const trigger = screen.getByRole('combobox')
    expect(trigger).toHaveAccessibleName('Environment')
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await user.click(trigger)
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(trigger).toHaveAttribute('aria-controls', listbox()!.id)
    expect(trigger.getAttribute('aria-activedescendant')).toBe(
      screen.getByRole('option', { name: /production/ }).id,
    )
  })

  it('cannot be opened when it is disabled', async () => {
    const user = userEvent.setup()
    render(<Select label="Environment" value="" options={options} onChange={() => {}} disabled />)
    await user.click(screen.getByRole('combobox'))
    expect(listbox()).toBeNull()
  })

  it('falls back to the empty label when the value matches no option', () => {
    render(<Select label="Environment" value="gone" options={options} onChange={() => {}} empty="Nothing selected" />)
    expect(screen.getByRole('combobox')).toHaveTextContent('Nothing selected')
  })
})
