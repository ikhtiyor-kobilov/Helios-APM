import { describe, expect, it } from 'vitest'

import { uz } from './locales/uz'

/*
 * The Uzbek catalogue's rules, from docs/i18n/uz-atamalar.md.
 *
 * Uzbek Latin writes oʻ and gʻ with U+02BB and the tutuq belgisi with U+02BC.
 * Both are letters to Unicode, so a word that holds one stays one word for
 * search, double-click selection and line breaking; the quotation marks that
 * look like them (U+2018, U+2019) and the ASCII apostrophe split it in two.
 */

const entries = Object.entries(uz)

function offenders(test: (value: string) => boolean): string[] {
  return entries.filter(([, value]) => test(value)).map(([key, value]) => `${key}: ${value}`)
}

describe('the Uzbek catalogue', () => {
  it('writes oʻ and gʻ with U+02BB', () => {
    expect(offenders((v) => /[oOgG][‘’'`]/.test(v))).toEqual([])
  })

  it('writes the tutuq belgisi, and a suffix on a foreign word, with U+02BC', () => {
    expect(offenders((v) => /\p{L}[‘’']\p{L}/u.test(v))).toEqual([])
  })

  // "{duration} dan" splits a word in two: Uzbek joins the suffix, directly
  // after a value ({duration}dan) and with U+02BC after a name ({service}ʼga).
  it('joins a suffix to its placeholder', () => {
    expect(offenders((v) => /\}%? (da|dan|ga|ni|ning|gacha|dagi)(?=[\s,.:;)]|$)/.test(v))).toEqual([])
  })

  // The same split after a name, code or a number: "API ni", "80% dan".
  // A name takes U+02BC (APIʼni); a percentage is written out (80 foizdan).
  it('joins a suffix to a foreign word, code or a percentage', () => {
    expect(offenders((v) => /[A-Za-z0-9_./×%)`] (da|dan|ga|ni|ning|gacha|dagi)(?=[\s,.:;)]|$)/.test(v))).toEqual([])
  })

  it('quotes with “ and ”, not guillemets', () => {
    expect(offenders((v) => /[«»]/.test(v))).toEqual([])
  })

  // The terms the standard translates (section 3), in prose: a placeholder,
  // `code` or an identifier such as service.version or /api/health keeps the
  // English it names.
  const TRANSLATED: [RegExp, string][] = [
    [/\bservis/i, 'xizmat'],
    [/\bbackend/i, 'tashqi xizmat'],
    [/\bpolic(y|ies)/i, 'siyosat'],
    [/\bhealth qoida/i, 'holat qoidasi'],
    [/\bsynthetic\b/i, 'sintetik'],
    [/\bcritical path/i, 'kritik yoʻl'],
    [/\broot(ʼ|\b)/i, 'ildiz'],
    [/\bemail\b/i, 'e-pochta'],
    [/\bxatolik/i, 'xato'],
    [/\bbucket/i, 'vaqt oraligʻi'],
    [/\bbaseline/i, 'odatdagi qiymat'],
    [/\bgarbage collection/i, 'xotira tozalash (GC)'],
    [/\bnafaqa/i, 'arxivlash'],
    [/\bseans/i, 'sessiya'],
    [/\bleak/i, 'sizish'],
    [/\basosiy sabab/i, 'ildiz sabab'],
    [/\blimit/i, 'chegara'],
    [/\blogin/i, 'kirish'],
    // Case-sensitive: SQL writes FOREIGN KEY in capitals.
    [/\bkey(ʼ|\b)/, 'kalit'],
    [/\brestart/i, 'qayta ishga tushirish'],
    [/\btaymaut/i, 'timeout'],
    [/\bdashboard/i, 'boshqaruv paneli'],
    [/\balert/i, 'ogohlantirish'],
    // Bare hisob is a calculation too; only the possessive forms name an account.
    [/\bhisob(ingiz|im|lari)\b/i, 'akkaunt'],
    // Calques and the forms the 2026-11-25 review replaced.
    [/\bbazaviy chiziq/i, 'odatdagi qiymat'],
    [/\bchelak/i, 'vaqt oraligʻi'],
    [/\bbarobar/i, 'baravar'],
    [/\boʻnlab vaqt/i, 'oʻn ikkita (a dozen)'],
    [/\bdvigatel/i, 'the engine: say what it did'],
    // The 2026-12-01 production read: word-for-word English the user could
    // not follow ("Bogʻliqlikka ulanib boʻlmadi").
    [/\bbogʻliqlik/i, 'chaqirilgan xizmat (dependency)'],
    [/\bulanishni rad et/i, 'ulanishni qabul qilmadi'],
    [/\boʻsishdan toʻxta/i, 'xatolar soni boshqa koʻpaymaydi'],
    [/\bnarigi tomon/i, 'chaqirilgan xizmat'],
  ]

  // The terms the standard keeps (section 3): writing them in Uzbek hides
  // the word the operator sees in logs, code and docs.
  const KEPT: [RegExp, string][] = [
    [/\beksportyor/i, 'exporter'],
    [/\bkonveyer/i, 'pipeline'],
    [/\bish vaqti (raqam|metrika|koʻrsatkich)/i, 'runtime'],
  ]
  it.each(KEPT)('keeps %s as the standard has it: %s', (pattern) => {
    expect(offenders((v) => pattern.test(prose(v)))).toEqual([])
  })
  const prose = (value: string) =>
    value.replace(/\{[^}]*\}|`[^`]*`|[\w.]+\([^)]*\)|[\w-]*[./_=:][\w./_=:-]*\w/g, ' ')

  it.each(TRANSLATED)('says %s in Uzbek: %s', (pattern) => {
    expect(offenders((v) => pattern.test(prose(v)))).toEqual([])
  })
})
