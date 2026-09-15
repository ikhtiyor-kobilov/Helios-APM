import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

type User = ReturnType<typeof userEvent.setup>

/*
 * Picking from one of the console's own dropdowns.
 *
 * `userEvent.selectOptions` drives a native `<select>`, and there are none
 * left: ui/Select.tsx renders a button and a listbox, so a pick is a click on
 * the trigger and a click on the row. That is two lines in every test that
 * filters anything, which is how it ends up written three different ways.
 *
 * `user` is passed in rather than made here when the test already has one —
 * a session set up with fake timers is not interchangeable with a fresh one.
 */
export async function pickOption(
  control: string | RegExp,
  option: string | RegExp,
  user: User = userEvent.setup(),
) {
  await user.click(screen.getByRole('combobox', { name: control }))
  await user.click(await screen.findByRole('option', { name: option }))
}

/**
 * Every option one of those dropdowns is offering, in order, with the popup
 * left closed behind it.
 *
 * `[...select.options]` used to answer this in one line. A listbox has to be
 * opened before its rows exist at all, which is a fair description of the
 * difference: the native control kept its options in the DOM whether or not
 * anybody could see them.
 *
 * The label only — an option that carries a second line puts both into its
 * accessible name, and a test asserting the names would be asserting the
 * explanations too.
 */
export async function optionLabels(
  control: string | RegExp,
  user: User = userEvent.setup(),
): Promise<string[]> {
  const trigger = screen.getByRole('combobox', { name: control })
  await user.click(trigger)
  const labels = screen
    .getAllByRole('option')
    .map((option) => option.querySelector('.sel-option-label')?.textContent ?? '')
  await user.click(trigger)
  return labels
}
