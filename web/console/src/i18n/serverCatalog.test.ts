import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

import { LOCALES, type Catalog } from './i18n'
import { en } from './locales/en'
import { ru } from './locales/ru'
import { uz } from './locales/uz'

/*
 * The part of these catalogues the server speaks.
 *
 * A Telegram chat or a mailbox has no console to translate for it, so the API
 * renders those messages itself (internal/i18n), from a copy of the keys it
 * needs embedded in the binary. This file is that copy's source of truth:
 * it fails when internal/i18n/catalog/*.json says something these catalogues
 * no longer do, and `make server-catalog` (UPDATE_SERVER_CATALOG=1) rewrites
 * the copy.
 */

const SERVER_PREFIXES = ['say.', 'alert.', 'changes.', 'notify.']
const DIR = join(__dirname, '..', '..', '..', '..', 'internal', 'i18n', 'catalog')
const sources: Record<(typeof LOCALES)[number], Catalog> = { en, uz, ru }

function serverPart(catalog: Catalog): string {
  const keys = Object.keys(catalog)
    .filter((key) => SERVER_PREFIXES.some((prefix) => key.startsWith(prefix)))
    .sort()
  const picked: Catalog = {}
  for (const key of keys) picked[key] = catalog[key]!
  return `${JSON.stringify(picked, null, 2)}\n`
}

describe('server catalogue', () => {
  for (const locale of LOCALES) {
    it(`internal/i18n/catalog/${locale}.json matches ${locale}.ts`, () => {
      const want = serverPart(sources[locale])
      const path = join(DIR, `${locale}.json`)
      if (process.env.UPDATE_SERVER_CATALOG) writeFileSync(path, want)
      expect(existsSync(path), `${path} is missing: run make server-catalog`).toBe(true)
      expect(readFileSync(path, 'utf8'), `run make server-catalog`).toBe(want)
    })
  }
})
