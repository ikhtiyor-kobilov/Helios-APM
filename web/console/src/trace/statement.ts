/*
 * A statement as the request ran it.
 *
 * A prepared statement arrives as its template, `VALUES (?, ?)`, and an agent
 * that captures bound values sends them beside it as db.query.parameter.0, .1…
 * Putting them back where the `?` stood is what a reader wants to see; without
 * them the template is returned unchanged. The agent sends no attribute for a
 * null value, so once any value is present a missing one reads as NULL.
 */

const PARAM = 'db.query.parameter.'
const NUMBER = /^-?\d+(\.\d+)?$/

export function filledStatement(statement: string, attributes?: Record<string, string> | null): string {
  if (!attributes || !Object.keys(attributes).some((key) => key.startsWith(PARAM))) return statement
  let out = ''
  let index = 0
  let quote = '' // the quote we are inside: a `?` in 'a?b' or "col?" is text
  for (const ch of statement) {
    if (quote) {
      if (ch === quote) quote = '' // '' (an escaped quote) closes and reopens: same result
    } else if (ch === "'" || ch === '"') {
      quote = ch
    } else if (ch === '?') {
      const value = attributes[PARAM + index++]
      out += value === undefined ? 'NULL' : NUMBER.test(value) ? value : `'${value.replaceAll("'", "''")}'`
      continue
    }
    out += ch
  }
  return out
}
