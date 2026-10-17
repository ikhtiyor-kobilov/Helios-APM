import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { GeneralBadge } from './GeneralBadge'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function mount(entry: string, service: string) {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <GeneralBadge service={service} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, statusText: '200', json: async () => ({ services: [] }) })))
})
afterEach(() => vi.unstubAllGlobals())

describe('GeneralBadge', () => {
  it("marks a record that names no service as everyone's, inside an application", () => {
    mount('/alerts?app=shop', '')
    expect(screen.getByText('General')).toBeInTheDocument()
  })

  it("says nothing about a record that names the application's service", () => {
    const { container } = mount('/alerts?app=shop', 'cart')
    expect(container.textContent).toBe('')
  })

  it('says nothing outside an application, where every record is general', () => {
    const { container } = mount('/alerts', '')
    expect(container.textContent).toBe('')
  })
})
