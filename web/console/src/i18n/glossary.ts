import type { Params } from './i18n'

/*
 * The glossary.
 *
 * Every term here is one an operator meets on a screen before they meet its
 * definition: a burn rate on the SLO page, an evidence score on an
 * investigation, a hotspot on the code panel. The list is ordered the way a
 * newcomer meets them, not alphabetically — an alphabetical glossary is a
 * reference, and this is a first read.
 *
 * The ids are catalogue key stems, so a term and its two lengths of
 * explanation live with the rest of the translations rather than in a second
 * place that has to be kept in step.
 */

export const GLOSSARY_TERMS = [
  'p99',
  'errorBudget',
  'burnRate',
  'firstBadEvent',
  'rootCauseScore',
  'blastRadius',
  'hotspot',
  'sampling',
] as const

export type GlossaryTerm = (typeof GLOSSARY_TERMS)[number]

export interface GlossaryEntry {
  id: GlossaryTerm
  term: string
  /** One sentence, for a tooltip beside the number itself. */
  short: string
  /** The paragraph, for the glossary page and the expanded popover. */
  long: string
}

export function glossaryEntries(
  t: (key: string, params?: Params) => string,
  terms: readonly GlossaryTerm[] = GLOSSARY_TERMS,
): GlossaryEntry[] {
  return terms.map((id) => ({
    id,
    term: t(`glossary.${id}.term`),
    short: t(`glossary.${id}.short`),
    long: t(`glossary.${id}.long`),
  }))
}
