import { describe, expect, it } from 'vitest'

import { UNASSIGNED_APP } from '../lib/app'
import { NAV_GROUPS, itemSearch, navGroups, repeatTarget, visibleGroups } from './Sidebar'

const all = () => true
const none = () => false

function links(groups: ReturnType<typeof visibleGroups>): string[] {
  return groups.flatMap((group) => group.items.map((item) => item.to))
}

describe('the navigation rail', () => {
  /*
   * The rail was fourteen links in one column, which is a list that can only
   * be used by somebody who has already learnt it. These say the grouping is
   * the grouping and not an arbitrary reordering: the ways of asking why
   * a service is slow belong together, and what shipped belongs with them
   * rather than eight links away from the traces it explains.
   */
  it('puts the readings of one system in one group, with the change log', () => {
    const investigate = NAV_GROUPS.find((group) => group.labelKey === 'nav.group.investigate')
    expect(investigate?.items.map((item) => item.to)).toEqual([
      '/traces',
      '/logs',
      '/changes',
    ])
  })

  it('keeps every link it had', () => {
    expect(links(visibleGroups(NAV_GROUPS, all, undefined)).sort()).toEqual(
      [
        '/admin',
        '/applications',
        '/alerts',
        '/changes',
        '/dashboards',
        '/databases',
        '/events',
        '/guide',
        '/incidents',
        '/infrastructure',
        '/logs',
        '/resources',
        '/services',
        '/setup',
        '/traces',
        '/transactions',
      ].sort(),
    )
  })

  it('names every group and every link from the catalogue', () => {
    for (const group of NAV_GROUPS) {
      if (group.labelKey !== undefined) expect(group.labelKey).toMatch(/^nav\./)
      for (const item of group.items) expect(item.labelKey).toMatch(/^nav\./)
    }
  })

  it('drops what this principal may not read', () => {
    const shown = links(visibleGroups(NAV_GROUPS, none, undefined))
    expect(shown).not.toContain('/admin')
    expect(shown).not.toContain('/alerts')
    expect(shown).not.toContain('/incidents')
    // And what needs no permission is still there.
    expect(shown).toContain('/services')
    expect(shown).toContain('/traces')
  })

  /*
   * A group that has lost every link it had must not leave its heading
   * standing over nothing: an "Respond" with no rows under it reads as a rail
   * that failed to load.
   */
  it('takes the heading away with the last link under it', () => {
    const groups = visibleGroups(NAV_GROUPS, none, undefined)
    expect(groups.map((group) => group.labelKey)).not.toContain('nav.group.respond')
  })

  it('offers no pillar this instance does not store', () => {
    const shown = links(
      visibleGroups(NAV_GROUPS, all, { logs: false, metrics: true }),
    )
    expect(shown).not.toContain('/logs')
    expect(shown).toContain('/traces')
  })

  // An older API does not report them at all, and hiding a working view is
  // worse than offering one that turns out to be empty.
  it('assumes every pillar when the API does not say', () => {
    const shown = links(visibleGroups(NAV_GROUPS, all, undefined))
    expect(shown).toContain('/logs')
  })

  /*
   * There is no estate-wide map: it drew every application into one picture,
   * and "postgresql" became one node for every PostgreSQL in the estate. A
   * map is only ever an application's.
   */
  it('offers no map until an application is picked', () => {
    expect(links(navGroups(''))).not.toContain('/map')
    expect(navGroups('')[0]?.items[0]?.to).toBe('/applications')
  })

  // Eleven links under one name were a list nobody read to the end; they fall
  // under the estate rail's three questions, so a link stays where it was.
  it("turns into the application's own sections once one is picked", () => {
    const groups = navGroups('shop')
    expect(groups.map((group) => group.labelKey)).toEqual([
      'nav.group.watch',
      'nav.group.investigate',
      'nav.group.respond',
      'nav.group.general',
      undefined,
    ])
    expect(groups[0]?.items.map((item) => item.to)).toEqual(['/applications/shop', '/map', '/tiers', '/transactions', '/databases'])
    expect(groups[1]?.items.map((item) => item.to)).toEqual(['/traces', '/errors', '/performance', '/logs', '/changes'])
    expect(groups[2]?.items.map((item) => item.to)).toEqual(['/events', '/alerts'])
    expect(groups[3]?.items[0]).toMatchObject({ to: '/applications', clearApp: true })
  })

  // The console's own pages are pinned under the list, in both shapes of the
  // rail, so a short screen cannot scroll them out of reach.
  it('pins setup, the guide and the admin screens under the list', () => {
    for (const app of ['', 'shop']) {
      const groups = navGroups(app)
      const pinned = groups.filter((group) => group.footer).flatMap((group) => group.items.map((item) => item.to))
      expect(pinned).toEqual(['/setup', '/guide', '/admin'])
      const listed = groups.filter((group) => !group.footer).flatMap((group) => group.items.map((item) => item.to))
      expect(listed).not.toContain('/setup')
    }
  })

  it('gives the unassigned services no overview, which they do not have', () => {
    const [own] = navGroups(UNASSIGNED_APP)
    expect(own?.items.some((item) => item.to.startsWith('/applications/'))).toBe(false)
    expect(own?.items[0]?.to).toBe('/map')
  })

  it('leaves the application behind on the way back to the list of them', () => {
    const general = navGroups('shop').find((group) => group.labelKey === 'nav.group.general')
    const applications = general!.items[0]!
    expect(itemSearch(applications, '?range=1h&app=shop')).toBe('?range=1h')
    const traces = navGroups('shop').flatMap((group) => group.items).find((item) => item.to === '/traces')!
    expect(itemSearch(traces, '?range=1h&app=shop')).toBe('?range=1h&app=shop')
    // Page three of this list is nobody's page three of that one.
    expect(itemSearch(traces, '?range=1h&page=3&page-x=2')).toBe('?range=1h')
  })

  it("goes back to every application when the open application's overview is clicked again", () => {
    const overview = navGroups('my shop')[0]!.items[0]!
    expect(repeatTarget(overview, '/applications/my%20shop', '?range=1h&app=my+shop')).toEqual({ pathname: '/applications', search: '?range=1h' })
    expect(repeatTarget(overview, '/traces', '?app=my+shop')).toBeNull()
  })
})

describe('a section an account is not shown', () => {
  it('is not offered in the rail', () => {
    const canSee = (section: string | undefined) => section !== 'logs'
    const links = visibleGroups(navGroups('shop'), () => true, undefined, canSee).flatMap((group) => group.items.map((item) => item.to))
    expect(links).not.toContain('/logs')
    expect(links).toContain('/traces')
  })

  it('takes the map of the application with it', () => {
    const canSee = (section: string | undefined) => section !== 'map'
    const links = visibleGroups(navGroups('shop'), () => true, undefined, canSee).flatMap((group) => group.items.map((item) => item.to))
    expect(links).not.toContain('/map')
  })
})
