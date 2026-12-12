import type { Health } from '../lib/health'

/*
 * What the wall display shows, in what order, a page at a time.
 */

const RANK: Record<Health, number> = { critical: 0, error: 1, warn: 2, ok: 3, idle: 4 }

export interface TvService {
  name: string
  health: Health
  calls: number
}

/**
 * The starred services when there are any — the wall watches what the team
 * watches — otherwise every service. Worst first, then busiest: a room
 * glancing at a screen reads the top-left tile, and that should be the one
 * on fire.
 */
export function tvOrder(services: readonly TvService[], watched: readonly string[]): TvService[] {
  const chosen = watched.length > 0 ? services.filter((service) => watched.includes(service.name)) : [...services]
  // A starred service that sent nothing is still on the wall, as idle.
  if (watched.length > 0) {
    for (const name of watched) {
      if (!chosen.some((service) => service.name === name)) chosen.push({ name, health: 'idle', calls: 0 })
    }
  }
  return chosen.sort((a, b) => RANK[a.health] - RANK[b.health] || b.calls - a.calls || a.name.localeCompare(b.name))
}

/** How many pages the tiles make, and which ones are on page `page`. */
export function tvPage<T>(items: readonly T[], perPage: number, page: number): { items: T[]; page: number; pages: number } {
  const pages = Math.max(1, Math.ceil(items.length / perPage))
  const at = ((page % pages) + pages) % pages
  return { items: items.slice(at * perPage, (at + 1) * perPage), page: at, pages }
}
