import { apiDelete, apiGet, apiPost } from './client'
import type { TimeRangeJSON } from './types'
import type { WindowParams } from './services'

/* --- business journeys ----------------------------------------------------- */

/** One business transaction in a journey, named as the transaction list
 *  names it. */
export interface JourneyStep {
  service: string
  transaction: string
}

/** Transactions a customer goes through in order, read as a funnel. */
export interface Journey {
  id: number
  name: string
  steps: JourneyStep[]
  /** How long a user has from the first step to the last. */
  window_minutes: number
  note: string
  created_by?: number
  created_at: string
}

export interface FunnelStep extends JourneyStep {
  /** Users who did this step after every earlier one, inside the window. */
  users: number
  /** Over the previous step's users; 1 for the first. */
  conversion: number
  /** Over the first step's users. */
  overall: number
}

export interface Funnel {
  journey: Journey
  range: TimeRangeJSON
  steps: FunnelStep[]
  /** Of the first step's `calls` entry spans, how many named a user. None of
   *  many is a funnel that cannot be read, not one nobody walked through. */
  identified: number
  calls: number
}

export function getJourneys(signal?: AbortSignal): Promise<{ journeys: Journey[] | null }> {
  return apiGet('/journeys', signal ? { signal } : {})
}

export function getJourneyFunnel(id: number, window: WindowParams, signal?: AbortSignal): Promise<Funnel> {
  return apiGet<Funnel>(`/journeys/${id}/funnel`, { params: { ...window }, ...(signal ? { signal } : {}) })
}

export function createJourney(journey: { name: string; steps: JourneyStep[]; window_minutes: number }): Promise<Journey> {
  return apiPost<Journey>('/journeys', journey)
}

export function deleteJourney(id: number): Promise<void> {
  return apiDelete<void>(`/journeys/${id}`)
}
