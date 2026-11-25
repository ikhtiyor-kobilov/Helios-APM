import { beforeAll, describe, expect, it } from 'vitest'

import { catalogs, loadCatalog } from '../i18n/catalogs'
import { translate, type Locale } from '../i18n/i18n'
import { severityLabel } from './severity'

beforeAll(async () => {
  await loadCatalog('uz')
  await loadCatalog('ru')
})

const tIn = (locale: Locale) => (key: string) => translate(catalogs, locale, key)

describe('severityLabel', () => {
  it('names every severity the API sends in the reader’s language', () => {
    expect(severityLabel(tIn('uz'), 'medium')).toBe('Oʻrta')
    expect(severityLabel(tIn('uz'), 'low')).toBe('Past')
    expect(severityLabel(tIn('ru'), 'critical')).not.toBe('critical')
    for (const severity of ['none', 'info', 'low', 'medium', 'warning', 'high', 'critical']) {
      expect(severityLabel(tIn('uz'), severity)).not.toBe(`severity.${severity}`)
    }
  })

  it('shows a severity it does not know as the API sent it', () => {
    expect(severityLabel(tIn('uz'), 'catastrophic')).toBe('catastrophic')
  })
})
