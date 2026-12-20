import { getPreferences, setPreferences } from './api'
import type { UserPreferences } from './api'
import { setClock } from './clock'
import { setMotion } from './motion'

/*
 * The account's preferences as this tab last saw them, and the one way to
 * change some of them.
 *
 * A change reads the account again and writes back only what it changes: the
 * page's copy has not seen a star clicked in another tab since it loaded, and
 * writing it back whole would take that star away.
 *
 * The snapshot is for code that is not a component — the desktop notifier
 * asks it whether an incident is loud enough, and whether it is quiet hours.
 */

let current: UserPreferences = {}

export function rememberedPreferences(): UserPreferences {
  return current
}

/** Puts what does not live in the URL in force: zone, hour cycle, motion,
 *  density, chart tables. Language and theme have providers of their own. */
export function applyPreferences(prefs: UserPreferences) {
  current = prefs
  setClock({ timeZone: prefs.time_zone, hourCycle: prefs.hour_cycle })
  setMotion(prefs.motion)
  if (prefs.density) document.documentElement.dataset.density = prefs.density
  else delete document.documentElement.dataset.density
  // charts/chart.css hides every chart's Table button unless this is set.
  if (prefs.chart_tables === 'show') document.documentElement.dataset.chartTables = 'show'
  else delete document.documentElement.dataset.chartTables
}

export async function patchPreferences(patch: Partial<UserPreferences>): Promise<UserPreferences> {
  const fresh = await getPreferences()
  const saved = await setPreferences({ ...fresh, ...patch })
  applyPreferences(saved)
  return saved
}
