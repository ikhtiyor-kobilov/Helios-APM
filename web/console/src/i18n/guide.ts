import type { Params } from './i18n'

/*
 * The guide.
 *
 * The tour is four cards shown once, and the glossary defines the words on the
 * screens. Between them there was nothing that answered the question a new
 * operator actually arrives with — what is this, and how do its parts fit —
 * and a console with eleven pages does not explain itself by being opened.
 *
 * So: eight sections, in the order somebody meets them rather than the order
 * they were built, each one paragraph and each ending where it is talking
 * about. It is a first read, not a manual; the manual is docs/operations.md
 * and it is for the person running the instance, not the person using it.
 *
 * The ids are catalogue key stems, exactly as the glossary's are, so the words
 * live with the rest of the translations rather than in a second place that
 * has to be kept in step.
 */

export interface GuideSection {
  id: string
  /** Where the section is describing. Absent for the two that describe the
   *  product rather than a screen. */
  to?: string
}

export const GUIDE_SECTIONS: readonly GuideSection[] = [
  { id: 'what' },
  { id: 'signals', to: '/traces' },
  { id: 'window' },
  { id: 'map', to: '/map' },
  { id: 'rca', to: '/incidents' },
  { id: 'slo', to: '/slos' },
  { id: 'changes', to: '/changes' },
  { id: 'connect', to: '/setup' },
]

export interface GuideEntry extends GuideSection {
  title: string
  body: string
  /** What the link says. Absent exactly when `to` is. */
  link?: string
}

export function guideEntries(
  t: (key: string, params?: Params) => string,
  sections: readonly GuideSection[] = GUIDE_SECTIONS,
): GuideEntry[] {
  return sections.map((section) => ({
    ...section,
    title: t(`guide.${section.id}.title`),
    body: t(`guide.${section.id}.body`),
    ...(section.to ? { link: t(`guide.${section.id}.link`) } : {}),
  }))
}
