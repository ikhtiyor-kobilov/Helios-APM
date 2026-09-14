import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { Delta } from './Delta'
import { I18nProvider } from '../i18n/I18nProvider'

function show(ui: React.ReactNode) {
  return render(<I18nProvider>{ui}</I18nProvider>)
}

describe('Delta', () => {
  it('shows nothing at all without a baseline', () => {
    const { container } = show(<Delta now={0.05} before={undefined} unit="points" polarity="up-is-bad" metric="Errors" />)
    expect(container.textContent).toBe('')
  })

  it('marks a rise in the error rate as worse', () => {
    show(<Delta now={0.05} before={0.01} unit="points" polarity="up-is-bad" metric="Errors" />)
    const el = screen.getByText('+4.0 pp')
    expect(el).toHaveAttribute('data-verdict', 'bad')
  })

  it('marks a fall in the error rate as better', () => {
    show(<Delta now={0.01} before={0.05} unit="points" polarity="up-is-bad" metric="Errors" />)
    expect(screen.getByText('−4.0 pp')).toHaveAttribute('data-verdict', 'good')
  })

  it('does not grade throughput', () => {
    // Twice the traffic is news, not a fault; colouring it would cry wolf on
    // every peak.
    show(<Delta now={200} before={100} unit="ratio" polarity="neutral" metric="Calls" />)
    expect(screen.getByText('+100%')).toHaveAttribute('data-verdict', 'neutral')
  })

  it('says a metric with no history is new, in words from the catalogue', () => {
    show(<Delta now={10} before={0} unit="ratio" polarity="up-is-bad" metric="Calls" />)
    expect(screen.getByText('new')).toBeInTheDocument()
  })
})
