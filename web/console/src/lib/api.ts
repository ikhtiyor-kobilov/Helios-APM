/*
 * The typed client for the HELIOS read API.
 *
 * Requests are relative to the current origin. The Go binary serves the app
 * and mounts the API under /api/ on the same listener, so there is no base URL
 * to configure and nothing to rebuild when the console moves to another
 * address.
 *
 * The shapes below mirror internal/model. Durations are nanoseconds with an
 * _ns suffix, exactly as the API sends them; nothing is converted here.
 *
 * The client is split by area under ./api/, and this file re-exports all of
 * it, so every page keeps importing from one place.
 */

export * from './api/types'
export * from './api/client'
export * from './api/services'
export * from './api/requests'
export * from './api/auth'
export * from './api/admin'
export * from './api/setup'
export * from './api/alerting'
export * from './api/slos'
export * from './api/logs'
export * from './api/metrics'
export * from './api/analysis'
export * from './api/incidents'
export * from './api/causal'
export * from './api/code'
export * from './api/views'
export * from './api/detection'
export * from './api/journeys'
export * from './api/analytics'
export * from './api/databaseActivity'
