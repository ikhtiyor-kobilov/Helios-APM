import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { Guide } from './Guide'
import { I18nProvider } from '../i18n/I18nProvider'
import { GUIDE_SECTIONS, guideEntries } from '../i18n/guide'
import { catalogs } from '../i18n/catalogs'
import { LOCALES } from '../i18n/i18n'

/*
 * The guide is a page of translated prose, which is exactly the shape of thing
 * that ships with a key rendered raw. So: every section has words in every
 * language, and every section that claims to lead somewhere does.
 */

function renderGuide() {
  return render(
    <MemoryRouter>
      <I18nProvider>
        <Guide />
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('guide', () => {
  it('ends every section on the screen it describes', () => {
    renderGuide()

    for (const section of GUIDE_SECTIONS) {
      if (!section.to) continue
      const links = screen.getAllByRole('link')
      expect(links.some((link) => link.getAttribute('href') === section.to)).toBe(true)
    }
  })

  it('carries a heading per section and none of them a raw key', () => {
    renderGuide()

    const headings = screen.getAllByRole('heading', { level: 2 })
    // The eight sections plus the closing pointer at the glossary.
    expect(headings).toHaveLength(GUIDE_SECTIONS.length + 1)
    for (const heading of headings) {
      expect(heading.textContent).not.toMatch(/^guide\./)
    }
  })

  it.each(LOCALES)('is written in %s, not falling back to English keys', (locale) => {
    const catalog = catalogs[locale] ?? {}
    const entries = guideEntries((key) => catalog[key] ?? `MISSING:${key}`)

    for (const entry of entries) {
      expect(entry.title).not.toMatch(/^MISSING:/)
      expect(entry.body).not.toMatch(/^MISSING:/)
      // A body short enough to be a placeholder is one nobody wrote.
      expect(entry.body.length).toBeGreaterThan(80)
      if (entry.to) expect(entry.link).not.toMatch(/^MISSING:/)
      else expect(entry.link).toBeUndefined()
    }
  })
})
