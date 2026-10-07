import type { ApiKey } from './admin'
import { apiGet, apiPost } from './client'

/* --- quick setup ---------------------------------------------------------- */

export type SetupTargetKind = 'language' | 'platform'

export interface SetupTarget {
  id: string
  label: string
  kind: SetupTargetKind
  summary: string
  docs_url?: string
  auto_instrumented: boolean
}

export interface SetupSnippet {
  title: string
  filename?: string
  language: string
  body: string
}

export interface SetupInstructions {
  target: SetupTarget
  snippets: SetupSnippet[]
  notes: string[] | null
}

export type SetupState =
  | 'waiting'
  | 'connected'
  | 'key_rejected'
  | 'payload_rejected'
  | 'throttled'
  | 'wrong_service'

export interface SetupStatus {
  state: SetupState
  service: string
  headline: string
  hint?: string
  spans: number
  first_seen_at?: string
  last_seen_at?: string
  other_services?: string[] | null
  detail?: string
}

export function getSetupTargets(signal?: AbortSignal): Promise<{ targets: SetupTarget[] }> {
  return apiGet<{ targets: SetupTarget[] }>('/setup/targets', signal ? { signal } : {})
}

/** The key travels in a POST body, never a query string: a key in a URL is a
 *  key in an access log and in this browser's history. */
export function getSetupSnippet(input: {
  target: string
  service: string
  environment?: string
  api_key?: string
}): Promise<SetupInstructions> {
  return apiPost<SetupInstructions>('/setup/snippet', input)
}

export interface MintedSetupKey {
  api_key: ApiKey
  key_shown_once: string
  key_prefix: string
  instructions?: SetupInstructions
}

export function mintSetupKey(input: {
  service: string
  environment?: string
  target?: string
}): Promise<MintedSetupKey> {
  return apiPost<MintedSetupKey>('/setup/keys', input)
}

export function getSetupStatus(
  params: { service: string; env?: string; key_prefix?: string },
  signal?: AbortSignal,
): Promise<SetupStatus> {
  return apiGet<SetupStatus>('/setup/status', { params, ...(signal ? { signal } : {}) })
}
