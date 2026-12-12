import { describe, expect, it } from 'vitest'

import { en } from '../i18n/locales/en'
import { SETTING_ENTRIES, settingEntries } from './settingsIndex'

describe('the settings index', () => {
  it('names every entry with a key the catalogue has, once each', () => {
    for (const entry of SETTING_ENTRIES) {
      expect(en[entry.labelKey], entry.labelKey).toBeDefined()
      expect(en[entry.whereKey], entry.whereKey).toBeDefined()
    }
    expect(new Set(SETTING_ENTRIES.map((entry) => entry.id)).size).toBe(SETTING_ENTRIES.length)
  })

  it('offers only what the principal may read', () => {
    const viewer = settingEntries(() => false)
    expect(viewer.every((entry) => entry.id.startsWith('account:'))).toBe(true)
    expect(settingEntries(() => true).some((entry) => entry.to === '/admin/settings#raw-days')).toBe(true)
  })
})
