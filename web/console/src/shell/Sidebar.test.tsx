import { describe, expect, it } from 'vitest'

import { UNASSIGNED_APP } from '../lib/app'
import { NAV_GROUPS, navGroups, repeatTarget, sectionOf, startsOpen, visibleGroups } from './Sidebar'

const all = () => true
const none = () => false

function links(groups: ReturnType<typeof visibleGroups>): string[] {
  return groups.flatMap((group) => group.items.map((item) => item.to))
}

describe('the navigation rail', () => {
  /*
   * The rail was fourteen links in one column, which is a list that can only
   * be used by somebody who has already learnt it. These say the grouping is
   * the grouping and not an arbitrary reordering: the four ways of asking why
   * a service is slow belong together, and what shipped belongs with them
   * rather than eight links away from the traces it explains.
   */
  it('puts the three readings of one system in one group, with the change log', () => {
    const analytics = NAV_GROUPS.find((group) => group.id === 'analytics')
    expect(analytics?.items.map((item) => item.to)).toEqual([
      '/traces',
      '/logs',
      '/metrics',
      '/changes',
    ])
  })

  it('keeps every link it had', () => {
    expect(links(visibleGroups(NAV_GROUPS, all, undefined)).sort()).toEqual(
      [
        '/admin',
        '/applications',
        '/alerts',
        '/backends',
        '/changes',
        '/dashboards',
        '/databases',
        '/events',
        '/guide',
        '/incidents',
        '/infrastructure',
        '/logs',
        '/metrics',
        '/report',
        '/services',
        '/setup',
        '/slos',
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
    expect(shown).not.toContain('/slos')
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
    expect(groups.map((group) => group.labelKey)).not.toContain('nav.alertRespond')
  })

  it('offers no pillar this instance does not store', () => {
    const shown = links(
      visibleGroups(NAV_GROUPS, all, { logs: true, metrics: false }),
    )
    expect(shown).toContain('/logs')
    expect(shown).not.toContain('/metrics')
  })

  // An older API does not report them at all, and hiding a working view is
  // worse than offering one that turns out to be empty.
  it('assumes every pillar when the API does not say', () => {
    const shown = links(visibleGroups(NAV_GROUPS, all, undefined))
    expect(shown).toContain('/logs')
    expect(shown).toContain('/metrics')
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

  it("shows the open section's links, classic APM-style", () => {
    expect(sectionOf('/traces/abc', '').id).toBe('analytics')
    expect(sectionOf('/services/checkout', '').id).toBe('applications')
    expect(sectionOf('/traces', 'shop').id).toBe('applications')
    expect(links(navGroups('', '/alerts'))).toEqual(['/events', '/alerts', '/incidents', '/slos'])
  })

  it("turns into the application's own sections once one is picked", () => {
    const [own, troubleshoot] = navGroups('shop')
    expect(own?.label).toBe('shop')
    expect(own?.items.map((item) => item.to)).toEqual([
      '/applications/shop',
      '/map',
      '/transactions',
      '/tiers',
      '/backends',
      '/databases',
    ])
    expect(troubleshoot?.labelKey).toBe('nav.group.troubleshoot')
    expect(troubleshoot?.items.map((item) => item.to)).toEqual(['/performance', '/errors', '/traces'])
    expect(links(navGroups('shop'))).not.toContain('/applications')
  })

  it('draws the list of applications full width, with no rail', () => {
    expect(navGroups('', '/applications')).toEqual([])
    expect(navGroups('', '/')).toEqual([])
    expect(navGroups('shop', '/applications')).not.toEqual([])
  })

  it('starts a folded group open when the page on the screen is in it', () => {
    const analyze = navGroups('shop').find((group) => group.labelKey === 'nav.group.analyze')!
    expect(startsOpen(analyze, '/traces')).toBe(false)
    expect(startsOpen(analyze, '/logs')).toBe(true)
  })

  it('gives the unassigned services no overview, which they do not have', () => {
    const [own] = navGroups(UNASSIGNED_APP)
    expect(own?.items.some((item) => item.to.startsWith('/applications/'))).toBe(false)
    expect(own?.labelKey).toBe('nav.group.unassigned')
  })

  it("goes back to every application when the open application's overview is clicked again", () => {
    const overview = navGroups('my shop')[0]!.items[0]!
    expect(repeatTarget(overview, '/applications/my%20shop', '?range=1h&app=my+shop')).toEqual({ pathname: '/applications', search: '?range=1h' })
    expect(repeatTarget(overview, '/traces', '?app=my+shop')).toBeNull()
  })
})
