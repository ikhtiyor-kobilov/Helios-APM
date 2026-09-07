import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { I18nProvider } from '../i18n/I18nProvider'
import { Explain } from './Explain'
import { Glossary } from '../routes/Glossary'
import { GLOSSARY_TERMS } from '../i18n/glossary'

/*
 * The explainer and the glossary read from one catalogue, so what a popover
 * says during an incident and what the glossary says before one cannot drift.
 */

describe('Explain', () => {
  it('opens on a click and closes on Escape, because a hover cannot do either', async () => {
    render(
      <I18nProvider initial="en">
        <Explain term="burnRate" />
      </I18nProvider>,
    )
    const button = screen.getByRole('button')
    expect(button).toHaveAttribute('aria-expanded', 'false')

    await userEvent.click(button)
    expect(screen.getByRole('note')).toHaveTextContent(/spends the whole budget/)

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
  })

  it('explains in the reader’s language', async () => {
    render(
      <I18nProvider initial="ru">
        <Explain term="rootCauseScore" />
      </I18nProvider>,
    )
    await userEvent.click(screen.getByRole('button'))
    expect(screen.getByRole('note')).toHaveTextContent(/никогда не вероятность/)
  })
})

describe('Glossary', () => {
  it('defines every term the explainers can be pointed at', () => {
    render(
      <I18nProvider initial="en">
        <Glossary />
      </I18nProvider>,
    )
    for (const term of GLOSSARY_TERMS) {
      // Rendering the key itself is what a missing translation looks like.
      expect(screen.queryByText(`glossary.${term}.term`)).not.toBeInTheDocument()
    }
    expect(screen.getByRole('heading', { name: 'Burn rate' })).toBeInTheDocument()
    expect(screen.getAllByRole('heading').length).toBeGreaterThanOrEqual(GLOSSARY_TERMS.length)
  })
})
