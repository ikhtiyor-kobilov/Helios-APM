import { apiDelete, apiGet, apiPatch, apiPost, buildQuery } from './client'

/* Real user monitoring (internal/rum, internal/api/rum_*.go). Every figure is
 * counted from stored rows; null means it was not measured. */

export type RumPlatform = 'web' | 'android' | 'ios'

export interface RumApp {
  id: number
  name: string
  platform: RumPlatform
  public_key: string
  allowed_origins: string[]
  sample_rate: number
  enabled: boolean
  console: boolean
  created_at: string
  created_by: string
}

export interface RumAppInput {
  name: string
  platform: RumPlatform
  allowed_origins: string[]
  sample_rate: number
  enabled?: boolean
  console?: boolean
}

export interface RumAppPatch {
  allowed_origins?: string[]
  sample_rate?: number
  enabled?: boolean
  console?: boolean
}

export interface RumSummary {
  app: string
  platform: RumPlatform
  sessions: number
  page_views: number
  errors: number
  error_sessions: number
  crashes: number
  anrs: number
  load_p75_ms: number | null
  lcp_p75_ms: number | null
  inp_p75_ms: number | null
  cls_p75: number | null
  fcp_p75_ms: number | null
  ttfb_p75_ms: number | null
  requests: number
  failed_requests: number
  last_seen?: string
}

export interface RumSummaryRow extends RumSummary {
  id: number
  enabled: boolean
}

export interface RumVitalRatings {
  metric: string
  good: number
  needs_improvement: number
  poor: number
}

export interface RumSeriesPoint {
  at: string
  sessions: number
  page_views: number
  errors: number
  load_p75_ms: number | null
  lcp_p75_ms: number | null
  inp_p75_ms: number | null
  cls_p75: number | null
}

export interface RumOverview {
  summary: RumSummary
  ratings: RumVitalRatings[]
  series: RumSeriesPoint[]
  step: string
}

export interface RumPage {
  route: string
  views: number
  sessions: number
  errors: number
  load_p75_ms: number | null
  lcp_p75_ms: number | null
  inp_p75_ms: number | null
  cls_p75: number | null
  sample_url: string
}

export interface RumErrorGroup {
  fingerprint: string
  event: string
  type: string
  message: string
  source: string
  count: number
  sessions: number
  first_seen: string
  last_seen: string
  pages: string[] | null
  versions: string[] | null
}

export interface RumCount {
  value: string
  count: number
}

export interface RumOccurrence {
  at: string
  session_id: string
  page: string
  browser: string
  os: string
  app_version: string
  device: string
  trace_id?: string
  message: string
}

export interface RumErrorDetail {
  group: RumErrorGroup
  stack: string
  browsers: RumCount[]
  oses: RumCount[]
  versions: RumCount[]
  pages: RumCount[]
  occurrences: RumOccurrence[]
}

export interface RumRequest {
  method: string
  host: string
  path: string
  calls: number
  failed: number
  p50_ms: number
  p95_ms: number
  statuses: number[] | null
  sample_trace_id: string
  slow_trace_id: string
}

export interface RumSessionRow {
  id: string
  start: string
  end: string
  views: number
  errors: number
  browser: string
  os: string
  device: string
  app_version: string
  entry_page: string
  last_page: string
  user?: string
}

export interface RumTimelineItem {
  at: string
  kind: 'event' | 'span'
  name: string
  page?: string
  metric?: string
  value?: number | null
  rating?: string
  detail?: string
  fingerprint?: string
  duration_ms?: number
  status?: number
  failed?: boolean
  trace_id?: string
}

export interface RumSession {
  session: RumSessionRow
  timeline: RumTimelineItem[]
  truncated: boolean
}

export interface RumBreakdownRow {
  value: string
  sessions: number
  page_views: number
  errors: number
  lcp_p75_ms: number | null
  load_p75_ms: number | null
}

export interface RumEnvironments {
  browsers: RumBreakdownRow[] | null
  oses: RumBreakdownRow[] | null
  devices: RumBreakdownRow[] | null
  versions: RumBreakdownRow[] | null
  models: RumBreakdownRow[] | null
}

export interface RumAppStart {
  type: string
  count: number
  p50_ms: number
  p90_ms: number
  slow_trace_id: string
}

export interface RumWindow {
  from?: string
  to?: string
}

export interface RumSlice extends RumWindow {
  app: string
  env?: string
  route?: string
  browser?: string
  os?: string
  device_type?: string
  version?: string
}

const opts = (signal?: AbortSignal) => (signal ? { signal } : {})
const q = (params: RumSlice | RumWindow) => buildQuery({ ...params })

// --- apps -------------------------------------------------------------------

export function getRumApps(signal?: AbortSignal): Promise<{ apps: RumApp[] }> {
  return apiGet('/rum/apps', opts(signal))
}

export function createRumApp(input: RumAppInput): Promise<RumApp> {
  return apiPost('/rum/apps', input)
}

export function updateRumApp(id: number, patch: RumAppPatch): Promise<RumApp> {
  return apiPatch(`/rum/apps/${id}`, patch)
}

export function deleteRumApp(id: number): Promise<void> {
  return apiDelete(`/rum/apps/${id}`)
}

export function rotateRumKey(id: number): Promise<RumApp> {
  return apiPost(`/rum/apps/${id}/rotate-key`, {})
}

export interface ConsoleRum {
  enabled: boolean
  app?: string
  key?: string
  sample_rate?: number
}

export function getConsoleRum(signal?: AbortSignal): Promise<ConsoleRum> {
  return apiGet('/rum/console', opts(signal))
}

// --- experience ---------------------------------------------------------------

export function getRumSummary(w: RumWindow, signal?: AbortSignal): Promise<{ apps: RumSummaryRow[] }> {
  return apiGet(`/rum/summary${q(w)}`, opts(signal))
}

export function getRumOverview(s: RumSlice, signal?: AbortSignal): Promise<RumOverview> {
  return apiGet(`/rum/overview${q(s)}`, opts(signal))
}

export function getRumPages(s: RumSlice, signal?: AbortSignal): Promise<{ pages: RumPage[] }> {
  return apiGet(`/rum/pages${q(s)}`, opts(signal))
}

export function getRumErrors(s: RumSlice, signal?: AbortSignal): Promise<{ errors: RumErrorGroup[] }> {
  return apiGet(`/rum/errors${q(s)}`, opts(signal))
}

export function getRumError(s: RumSlice, fingerprint: string, signal?: AbortSignal): Promise<RumErrorDetail> {
  return apiGet(`/rum/errors/${encodeURIComponent(fingerprint)}${q(s)}`, opts(signal))
}

export function getRumRequests(s: RumSlice, signal?: AbortSignal): Promise<{ requests: RumRequest[] }> {
  return apiGet(`/rum/requests${q(s)}`, opts(signal))
}

export function getRumSessions(
  s: RumSlice & { errors?: 'true' },
  signal?: AbortSignal,
): Promise<{ sessions: RumSessionRow[] }> {
  return apiGet(`/rum/sessions${q(s)}`, opts(signal))
}

export function getRumSession(s: RumSlice, id: string, signal?: AbortSignal): Promise<RumSession> {
  return apiGet(`/rum/sessions/${encodeURIComponent(id)}${q(s)}`, opts(signal))
}

export function getRumEnvironments(s: RumSlice, signal?: AbortSignal): Promise<RumEnvironments> {
  return apiGet(`/rum/environments${q(s)}`, opts(signal))
}

export function getRumAppStarts(s: RumSlice, signal?: AbortSignal): Promise<{ starts: RumAppStart[] }> {
  return apiGet(`/rum/app-starts${q(s)}`, opts(signal))
}
