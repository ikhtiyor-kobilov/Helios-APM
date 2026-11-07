import type { ErrorClass } from '../lib/api'

/** The address of one error's problem card. */
export function problemHref(row: Pick<ErrorClass, 'service' | 'operation' | 'type' | 'message'>, search: string): { pathname: string; search: string } {
  const next = new URLSearchParams(search)
  next.delete('w')
  next.set('service', row.service)
  next.set('operation', row.operation)
  next.set('type', row.type ?? '')
  next.set('message', row.message ?? '')
  return { pathname: '/problem', search: `?${next.toString()}` }
}

/** An all-zero id is a failure the store kept no trace for: sampled away, or
 *  aged out. A link to it would be a link to a 404. */
export function hasTrace(row: Pick<ErrorClass, 'sample_trace'>): boolean {
  return !!row.sample_trace && !/^0+$/.test(row.sample_trace)
}
