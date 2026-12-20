import { useMemo } from 'react'

import { getApplications } from '../lib/api'
import type { RetiredService } from '../lib/api'
import { UNASSIGNED_APP } from '../lib/app'
import { resolveRange } from '../lib/timeRange'
import { useQueryState } from '../state/query'
import { useResource } from './useResource'

/**
 * The selected application's services, for the pages that narrow something the
 * server cannot narrow for them — the shell's service list, the live stream.
 *
 * Null while there is no application, and while its members are still being
 * read: a caller shows nothing under an application's name until it knows
 * what belongs to it, rather than the whole estate.
 */
export function useAppMembers(): { app: string; members: string[] | null; error: Error | null } {
  const { app, range, env } = useQueryState()
  const applications = useResource(
    (signal) =>
      app ? getApplications({ ...resolveRange(range), ...(env ? { env } : {}) }, signal) : Promise.resolve(null),
    [range.id, env, app],
  )
  const members = useMemo(() => {
    if (!app || !applications.data) return null
    if (app === UNASSIGNED_APP) return applications.data.unassigned ?? []
    return (applications.data.applications ?? []).find((a) => a.name === app)?.services ?? []
  }, [app, applications.data])
  return { app, members, error: applications.error }
}

/**
 * The retired services still sending telemetry: the selected application's,
 * or every application's when none is selected. Their rows are left out of
 * the lists a page shows, so the page names them instead of looking idle.
 */
export function useRetiredSending(): { retired: RetiredService[]; reload: () => void } {
  const { app, range, env } = useQueryState()
  const applications = useResource(
    (signal) => getApplications({ ...resolveRange(range), ...(env ? { env } : {}) }, signal),
    [range.id, env],
  )
  const retired = useMemo(
    () =>
      (applications.data?.applications ?? [])
        .filter((a) => !app || a.name === app)
        .flatMap((a) => a.retired_sending ?? []),
    [app, applications.data],
  )
  return { retired, reload: applications.reload }
}

/**
 * The application a service belongs to — the unassigned group when none — or
 * null until the applications are known. A link to a service's map has to
 * name its application, which may not be the one selected.
 */
export function useApplicationOf(service: string): string | null {
  const { range, env } = useQueryState()
  const applications = useResource(
    (signal) => getApplications({ ...resolveRange(range), ...(env ? { env } : {}) }, signal),
    [range.id, env],
  )
  return useMemo(() => {
    if (!applications.data) return null
    const owner = (applications.data.applications ?? []).find((a) => a.services.includes(service))
    return owner ? owner.name : UNASSIGNED_APP
  }, [applications.data, service])
}
