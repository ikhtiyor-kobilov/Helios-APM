import { afterEach, describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { I18nProvider, useI18n } from './I18nProvider'

/*
 * The provider's two jobs: the choice survives a reload, and a component
 * mounted without a provider still renders words rather than key names.
 */

function Probe() {
  const { t, tn, locale, setLocale, locales } = useI18n()
  return (
    <div>
      <p>{t('nav.incidents')}</p>
      <p>{tn('views.count', 3)}</p>
      <p data-testid="locale">{locale}</p>
      {locales.map((code) => (
        <button key={code} type="button" onClick={() => setLocale(code)}>
          {code}
        </button>
      ))}
    </div>
  )
}

afterEach(() => window.localStorage.clear())

describe('I18nProvider', () => {
  it('switches every string at once and remembers the choice', async () => {
    render(
      <I18nProvider initial="en">
        <Probe />
      </I18nProvider>,
    )
    expect(screen.getByText('Incidents')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'ru' }))

    expect(screen.getByText('Инциденты')).toBeInTheDocument()
    // Russian's plural rules apply, not English's.
    expect(screen.getByText('3 сохранённых вида')).toBeInTheDocument()
    expect(window.localStorage.getItem('helios.locale')).toBe('ru')
    // A screen reader and the browser's hyphenation both read this.
    expect(document.documentElement.lang).toBe('ru')
  })

  it('translates Uzbek with its single plural form', async () => {
    render(
      <I18nProvider initial="uz">
        <Probe />
      </I18nProvider>,
    )
    expect(screen.getByText('Insidentlar')).toBeInTheDocument()
    expect(screen.getByText('3 ta saqlangan ko‘rinish')).toBeInTheDocument()
  })

  it('falls back to English outside a provider rather than rendering key names', () => {
    render(<Probe />)
    expect(screen.getByText('Incidents')).toBeInTheDocument()
    expect(screen.getByTestId('locale')).toHaveTextContent('en')
  })
})
