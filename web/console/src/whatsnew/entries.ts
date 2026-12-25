/*
 * What changed, for the people using the console.
 *
 * A new entry goes at the top, with the next id, in the same change as what it
 * describes: entries ship in this bundle, so nobody reads about something that
 * has not reached them, and a rollback takes the news away with the feature.
 *
 * Written by hand rather than generated from commits. A commit says what the
 * code does ("a counter's rate across a gap is spread over the gap"); an entry
 * says what the reader will notice ("graphs no longer spike after a pause").
 * What a reader cannot notice — CI, refactors, tests — gets no entry at all.
 *
 * Its words are in the catalogues, as `whatsnew.entry.<slug>.title` and `.body`.
 */

export interface WhatsNewEntry {
  /** Only ever grows: the server keeps the newest id each person has seen. */
  id: number
  /** The catalogue keys' middle part. */
  slug: string
  /** The day it was written, YYYY-MM-DD. */
  date: string
  kind: 'feature' | 'fix'
  /** Worth interrupting for: the newest of these becomes the card after sign-in.
   *  Everything else only lights the bell. */
  highlight?: boolean
  /** The permission without which this is news about something the reader
   *  cannot use. */
  requires?: string
  /** Where to go and see it. */
  link?: string
}

export const WHATS_NEW: readonly WhatsNewEntry[] = [
  { id: 26, slug: 'channelSwitch', date: '2026-12-25', kind: 'feature', requires: 'channels:write', link: '/admin/channels' },
  { id: 25, slug: 'rateEdge', date: '2026-12-25', kind: 'fix', link: '/services' },
  { id: 24, slug: 'recovery', date: '2026-12-23', kind: 'feature', highlight: true, link: '/incidents' },
  { id: 23, slug: 'releaseCode', date: '2026-12-23', kind: 'fix', link: '/errors' },
  { id: 22, slug: 'fixRisk', date: '2026-12-23', kind: 'feature', link: '/incidents' },
  { id: 21, slug: 'certificate', date: '2026-12-23', kind: 'feature', requires: 'alerts:read', link: '/admin/synthetics' },
  { id: 20, slug: 'flowMap', date: '2026-12-09', kind: 'feature', highlight: true, link: '/map' },
  { id: 19, slug: 'errorsWhere', date: '2026-12-02', kind: 'feature', highlight: true, link: '/errors' },
  { id: 18, slug: 'agents', date: '2026-11-27', kind: 'feature', highlight: true, requires: 'settings:read', link: '/admin/agents' },
  { id: 17, slug: 'profiles', date: '2026-11-27', kind: 'feature', highlight: true },
  { id: 16, slug: 'deploysFromSpans', date: '2026-11-27', kind: 'feature', link: '/events' },
  { id: 15, slug: 'logRulePreview', date: '2026-11-27', kind: 'feature', requires: 'alerts:write', link: '/admin/rules' },
  { id: 14, slug: 'resourceAttrFilter', date: '2026-11-27', kind: 'fix', link: '/traces' },
  { id: 13, slug: 'resources', date: '2026-11-07', kind: 'feature', highlight: true, link: '/resources' },
  { id: 12, slug: 'problemCards', date: '2026-11-07', kind: 'feature', highlight: true, link: '/applications' },
  { id: 11, slug: 'preferences', date: '2026-11-07', kind: 'feature', link: '/account' },
  { id: 10, slug: 'realSky', date: '2026-11-07', kind: 'feature' },
  { id: 9, slug: 'accessControl', date: '2026-11-07', kind: 'feature', requires: 'users:write', link: '/admin' },
  { id: 8, slug: 'whatsNew', date: '2026-11-05', kind: 'feature', highlight: true },
  { id: 7, slug: 'confirmDelete', date: '2026-11-05', kind: 'fix' },
  { id: 6, slug: 'filterTyping', date: '2026-11-05', kind: 'fix' },
  { id: 5, slug: 'registry', date: '2026-11-05', kind: 'feature', requires: 'services:write', link: '/admin/registry' },
  { id: 4, slug: 'phoneMenu', date: '2026-10-31', kind: 'feature' },
  { id: 3, slug: 'callGraph', date: '2026-10-31', kind: 'feature', link: '/traces' },
  { id: 2, slug: 'counterGaps', date: '2026-10-31', kind: 'fix' },
  { id: 1, slug: 'channelLanguage', date: '2026-10-31', kind: 'feature', requires: 'settings:write', link: '/admin/settings' },
]
