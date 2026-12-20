import { afterEach, describe, expect, it } from 'vitest'

import { applyPreferences } from './preferences'

describe('applyPreferences', () => {
  afterEach(() => applyPreferences({}))

  it('turns the chart Table button on only when the account asked for it', () => {
    applyPreferences({})
    expect(document.documentElement.dataset.chartTables).toBeUndefined()
    applyPreferences({ chart_tables: 'show' })
    expect(document.documentElement.dataset.chartTables).toBe('show')
    applyPreferences({ chart_tables: 'hide' })
    expect(document.documentElement.dataset.chartTables).toBeUndefined()
  })
})
