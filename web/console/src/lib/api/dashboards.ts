import { apiDelete, apiGet, apiPost, apiPut } from './client'

/* --- dashboards people build (internal/model/dashboard.go) ----------------- */

export type RedSignal = 'rate' | 'errors' | 'latency'

export interface DashboardPanel {
  kind: 'red' | 'metric'
  title?: string
  /** Empty on a `red` panel: every service the reader may see, summed. */
  service?: string
  signal?: RedSignal
  metric?: string
  agg?: string
  /** Spans the page rather than sharing a row. */
  wide?: boolean
}

export interface Dashboard {
  id: number
  name: string
  panels: DashboardPanel[]
  shared: boolean
  owner_id: number
  owner: string
  created_at: string
  updated_at: string
}

export type DashboardInput = Pick<Dashboard, 'name' | 'panels' | 'shared'>

export function getDashboards(signal?: AbortSignal): Promise<{ dashboards: Dashboard[] }> {
  return apiGet<{ dashboards: Dashboard[] }>('/dashboards', signal ? { signal } : {})
}

export function getDashboard(id: number, signal?: AbortSignal): Promise<Dashboard> {
  return apiGet<Dashboard>(`/dashboards/${id}`, signal ? { signal } : {})
}

export function createDashboard(input: DashboardInput): Promise<Dashboard> {
  return apiPost<Dashboard>('/dashboards', input)
}

export function updateDashboard(id: number, input: DashboardInput): Promise<Dashboard> {
  return apiPut<Dashboard>(`/dashboards/${id}`, input)
}

export function deleteDashboard(id: number): Promise<void> {
  return apiDelete<void>(`/dashboards/${id}`)
}
