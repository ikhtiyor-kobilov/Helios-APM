import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

import { en } from '../i18n/locales/en'
import { uz } from '../i18n/locales/uz'
import { AUTOMATIC_RULE_NAMES, ruleTitle } from './ruleTitle'

const t = (catalog: Record<string, string>) => (key: string) => catalog[key] ?? key

describe('ruleTitle', () => {
  // The names the server provisions are stored in English. Keyed by that text,
  // like playbook steps: a renamed default falls back to what is stored rather
  // than showing another rule's words.
  it('names a provisioned rule in the reader’s language and leaves any other name alone', () => {
    expect(ruleTitle(t(uz), 'No telemetry')).toBe(uz['rules.auto.heartbeat'])
    expect(ruleTitle(t(uz), 'Error rate above 5%')).toBe(uz['rules.auto.errorRate'])
    expect(ruleTitle(t(uz), 'checkout p99')).toBe('checkout p99')
  })

  it('says each provisioned name the way the server spells it', () => {
    for (const [name, key] of Object.entries(AUTOMATIC_RULE_NAMES)) expect(en[key as keyof typeof en]).toBe(name)
  })

  it('knows every name internal/provision gives a rule', () => {
    const source = readFileSync(join(__dirname, '../../../../internal/provision/provision.go'), 'utf8')
    const names = [...source.matchAll(/^\s*Name:\s*"([^"]+)"/gm)].map((match) => match[1])
    expect(names.length).toBeGreaterThan(0)
    expect(names.sort()).toEqual(Object.keys(AUTOMATIC_RULE_NAMES).sort())
  })
})
