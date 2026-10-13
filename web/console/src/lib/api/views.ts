import { apiDelete, apiGet, apiPatch, apiPost } from './client'

/* --- saved views ----------------------------------------------------------- */

/** A named filter set on one page, private to the person who saved it. The
 *  filters are the page's own query string: every page filters by something
 *  different, and a typed shape would need a migration each time one grew a
 *  control. */
export interface SavedView {
  id: number
  name: string
  route: string
  /** The query string, without its leading '?'. */
  query: string
  created_at: string
  updated_at: string
}

export function getSavedViews(route?: string, signal?: AbortSignal): Promise<{ views: SavedView[] | null }> {
  return apiGet('/views', {
    ...(route ? { params: { route } } : {}),
    ...(signal ? { signal } : {}),
  })
}

export function saveView(view: { name: string; route: string; query: string }): Promise<SavedView> {
  return apiPost<SavedView>('/views', view)
}

export function deleteSavedView(id: number): Promise<void> {
  return apiDelete<void>(`/views/${id}`)
}

/* --- dashboards ------------------------------------------------------------ */

/** A panel's source. The set is closed and defined by the API: a panel that
 *  cannot be expressed as an endpoint that already exists does not go in, so
 *  there is no query language and no second charting path. */
export type PanelKind = 'red' | 'slo_burndown' | 'log_patterns' | 'metric' | 'heatmap' | 'incident_counts' | 'requests'

export interface DashboardPanel {
  id: number
  /** Place in the list. The API renumbers to 0..n-1 on write, so what comes
   *  back is the order it will be drawn in. */
  position: number
  title: string
  kind: PanelKind
  /** The source's parameters. Flat strings: they differ per kind and all end
   *  up in a query string. */
  params: Record<string, string>
  chart: string
  /** Width in columns out of twelve. */
  span: number
}

export interface Dashboard {
  id: number
  /** Set when the dashboard is shared with a team: readable by its members,
   *  still writable only by the owner. */
  team_id?: number
  name: string
  description: string
  /** The stored default window, e.g. '1h'. The shell's picker overrides it for
   *  the current visit. */
  window: string
  panels: DashboardPanel[]
  created_at: string
  updated_at: string
}

/** What one source accepts, as the API describes it. The panel form is built
 *  from this rather than from a copy in the console: two copies of a closed set
 *  drift, and the one that drifts produces a 400 nobody can explain. */
export interface PanelSource {
  kind: PanelKind
  required: string[]
  optional: string[]
  charts: string[]
}

export type PanelInput = Omit<DashboardPanel, 'id' | 'position'> & { position?: number }

export interface DashboardInput {
  name: string
  description?: string
  window?: string
  team_id?: number
  panels: PanelInput[]
}

/** A patch leaves absent fields alone. Sending `panels` replaces the whole
 *  list, which is how a reorder is saved. */
export interface DashboardPatch {
  name?: string
  description?: string
  window?: string
  /** 0 unshares the dashboard; there is no separate "clear" flag. */
  team_id?: number
  panels?: PanelInput[]
}

export function getDashboards(signal?: AbortSignal): Promise<{ dashboards: Dashboard[] | null }> {
  return apiGet('/dashboards', signal ? { signal } : {})
}

export function getDashboard(id: number, signal?: AbortSignal): Promise<Dashboard> {
  return apiGet<Dashboard>(`/dashboards/${id}`, signal ? { signal } : {})
}

export function getPanelSources(signal?: AbortSignal): Promise<{ sources: PanelSource[] }> {
  return apiGet('/panel-sources', signal ? { signal } : {})
}

export function createDashboard(dashboard: DashboardInput): Promise<Dashboard> {
  return apiPost<Dashboard>('/dashboards', dashboard)
}

export function updateDashboard(id: number, patch: DashboardPatch): Promise<Dashboard> {
  return apiPatch<Dashboard>(`/dashboards/${id}`, patch)
}

export function deleteDashboard(id: number): Promise<void> {
  return apiDelete<void>(`/dashboards/${id}`)
}
