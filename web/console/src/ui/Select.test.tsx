import { useState } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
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
  // The environment list is refreshed on a timer, so options can be replaced
  // while the popup is open. An active index left pointing past the end names
  // an option that is not there: the trigger's aria-activedescendant becomes a
  // dangling reference and Enter commits nothing.
  it('keeps its active row inside a list that shrinks under it', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()

    function Shrinking() {
      const [list, setList] = useState(options)
      return (
        <>
          <Select label="Environment" value="production" options={list} onChange={onChange} />
          <button type="button" onClick={() => setList(list.slice(0, 1))}>
            shrink
          </button>
        </>
      )
    }

    render(<Shrinking />)
    const trigger = screen.getByRole('combobox')
    trigger.focus()
    // Active lands on the last option, which the shrink is about to remove.
    await user.keyboard('{ArrowDown}{End}')
    fireEvent.click(screen.getByRole('button', { name: 'shrink' }))

    const remaining = screen.getAllByRole('option')
    expect(remaining).toHaveLength(1)
    expect(trigger.getAttribute('aria-activedescendant')).toBe(remaining[0].id)

    trigger.focus()
    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledWith('')
  })

  // Picked on pointerdown rather than mousedown: a tap on a phone or a pen on
  // a tablet is a pointer event, and the mouse events a browser synthesises
  // after one are both late and not guaranteed.
  it('commits a pick made with a non-mouse pointer', () => {
    const onChange = vi.fn()
    render(<Select label="Environment" value="production" options={options} onChange={onChange} />)
    fireEvent.click(screen.getByRole('combobox'))
    fireEvent.pointerDown(screen.getByRole('option', { name: /staging/ }), { pointerType: 'touch' })
    expect(onChange).toHaveBeenCalledWith('staging')
    expect(listbox()).toBeNull()
  })

  // A popup left hanging over a console whose window went away is stale by the
  // time anyone comes back to it, and on a wall display nobody ever does.
  it('closes when the window loses focus', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    await user.click(screen.getByRole('combobox'))
    expect(listbox()).not.toBeNull()
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })
    expect(listbox()).toBeNull()
  })

  // Where the caller already prints the name next to the control, the control
  // points at it instead of repeating it: a screen reader that reads the
  // visible label and then a button carrying the same words as aria-label says
  // "Environment" twice for one control.
  it('takes its name from a visible label when it is given one', () => {
    render(
      <>
        <span id="ctl-env-label">Environment</span>
        <Select
          label="Environment"
          labelledBy="ctl-env-label"
          value="production"
          options={options}
          onChange={() => {}}
        />
      </>,
    )
    const trigger = screen.getByRole('combobox')
    expect(trigger).toHaveAccessibleName('Environment')
    expect(trigger).toHaveAttribute('aria-labelledby', 'ctl-env-label')
    expect(trigger).not.toHaveAttribute('aria-label')
  })
})

/*
 * A list long enough to need filtering.
 *
 * Type-ahead alone matches on the first letters, which is the wrong end of a
 * name for the lists this console actually has: every service in a fleet is
 * `checkout-api`, `checkout-worker`, `checkout-web`, and the part that tells
 * them apart is at the end.
 */
const many: SelectOption[] = Array.from({ length: 14 }, (_, index) => ({
  value: `svc-${index}`,
  label: index === 3 ? 'checkout-api' : index === 7 ? 'checkout-worker' : `service-${index}`,
}))

describe('Select, when the list is long enough to filter', () => {
  function search() {
    return screen.queryByRole('searchbox')
  }

  it('offers a filter once the list passes the threshold', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    await user.click(screen.getByRole('combobox'))
    expect(search()).not.toBeNull()
  })

  it('leaves a short list alone', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    await user.click(screen.getByRole('combobox'))
    expect(search()).toBeNull()
  })

  it('can be asked for on a short list, and refused on a long one', async () => {
    const user = userEvent.setup()
    const { unmount } = render(
      <Select label="Environment" value="" options={options} onChange={() => {}} searchable />,
    )
    await user.click(screen.getByRole('combobox'))
    expect(search()).not.toBeNull()
    unmount()

    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} searchable={false} />)
    await user.click(screen.getByRole('combobox'))
    expect(search()).toBeNull()
  })

  it('narrows the list on anything the label contains, not only its start', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'work')
    expect(screen.getAllByRole('option')).toHaveLength(1)
    expect(screen.getByRole('option')).toHaveTextContent('checkout-worker')
  })

  it('commits the option the filter left behind', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Select label="Service" value="svc-0" options={many} onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'checkout-api')
    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledWith('svc-3')
  })

  // The active row is an index into what is on screen. A filter that shortens
  // the list without moving it leaves Enter committing whatever now happens to
  // sit at the old position — which is a different service.
  it('moves the active row back to the top when the filter changes', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Select label="Service" value="svc-0" options={many} onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.keyboard('{ArrowDown}{ArrowDown}')
    await user.type(search()!, 'checkout')
    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledWith('svc-3')
  })

  it('says so rather than showing an empty sheet', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'zzzz')
    expect(screen.queryAllByRole('option')).toHaveLength(0)
    expect(screen.getByRole('listbox')).toHaveTextContent(/nothing matches/i)
  })

  it('arrows through what the filter left, not through what it hid', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Select label="Service" value="svc-0" options={many} onChange={onChange} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'checkout')
    await user.keyboard('{ArrowDown}{Enter}')
    expect(onChange).toHaveBeenCalledWith('svc-7')
  })

  // Escape is the way back, and there are two things to go back from: the
  // filter that has been typed, and the popup itself.
  it('clears the filter on the first Escape and closes on the second', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'checkout')
    await user.keyboard('{Escape}')
    expect(screen.getByRole('listbox')).not.toBeNull()
    expect(search()).toHaveValue('')
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('reopens with an empty filter', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    await user.click(screen.getByRole('combobox'))
    await user.type(search()!, 'checkout')
    await user.keyboard('{Escape}{Escape}')
    await user.click(screen.getByRole('combobox'))
    expect(search()).toHaveValue('')
    expect(screen.getAllByRole('option')).toHaveLength(many.length)
  })

  // The focus is in the popup, so the searchbox is what a screen reader is
  // reading from: the active option has to be named there, not on a trigger
  // the reader has left behind.
  it('names the active option on the box that has the focus', async () => {
    const user = userEvent.setup()
    render(<Select label="Service" value="svc-0" options={many} onChange={() => {}} />)
    const trigger = screen.getByRole('combobox')
    await user.click(trigger)
    const box = search()!
    expect(document.activeElement).toBe(box)
    expect(box).toHaveAttribute('aria-controls', screen.getByRole('listbox').id)
    expect(box.getAttribute('aria-activedescendant')).toBe(
      screen.getByRole('option', { name: 'service-0' }).id,
    )
    expect(trigger).not.toHaveAttribute('aria-activedescendant')
  })
})
