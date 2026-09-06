import { useEffect, useMemo } from 'react'
import { useSearchParams } from 'react-router'

import { getFlamegraph, getProfileTypes } from '../lib/api'
import type { Flamegraph, ProfileTypeSummary, TimeRangeJSON } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { FlameGraph } from '../profile/FlameGraph'
import { buildFlameTree, formatProfileValue, shareOf, splitFrame, topFunctions } from '../profile/flame'
import type { FunctionStat } from '../profile/flame'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatCount, formatPercent, formatRelative } from '../lib/format'
import './profiles.css'

/*
 * Continuous profiling.
 *
 * Three pickers and one fetch. The catalogue says which (service, profile
 * type, sample type) triples actually have samples in the window, so the
 * pickers can only ever ask a question the store can answer — a profiling page
 * whose dropdowns offer combinations that return nothing is a page that reads
 * as broken when it is merely empty.
 *
 * The flamegraph and the top-functions table are two readings of the same
 * rows, built here rather than fetched twice: "where does the time go down
 * this path" and "which function is expensive wherever it is called" are the
 * two questions, and switching between them must not cost a round trip.
 */

export function Profiles() {
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()

  const service = params.get('service') ?? ''
  const profileType = params.get('type') ?? ''
  const sampleType = params.get('sample_type') ?? ''

  const setParam = (patch: Record<string, string>) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        for (const [key, value] of Object.entries(patch)) {
          if (value) next.set(key, value)
          else next.delete(key)
        }
        return next
      },
      { replace: true },
    )
  }

  const catalogue = useResource<{ range: TimeRangeJSON; types: ProfileTypeSummary[] | null }>(
    (signal) => getProfileTypes({ ...resolveWindow() }, signal),
    [range.id, env],
    refresh.ms,
  )

  const summaries = useMemo(() => catalogue.data?.types ?? [], [catalogue.data])

  const services = useMemo(
    () => [...new Set(summaries.map((entry) => entry.service))].sort(),
    [summaries],
  )
  const profileTypes = useMemo(
    () =>
      [
        ...new Set(
          summaries.filter((entry) => entry.service === service).map((entry) => entry.profile_type),
        ),
      ].sort(),
    [summaries, service],
  )
  const sampleTypes = useMemo(
    () =>
      [
        ...new Set(
          summaries
            .filter((entry) => entry.service === service && entry.profile_type === profileType)
            .map((entry) => entry.sample_type),
        ),
      ].sort(),
    [summaries, service, profileType],
  )

  /*
   * The selection follows the catalogue.
   *
   * A window change can retire the profile type that was on screen, and a
   * flamegraph left behind by a selection that no longer exists is the one
   * failure mode of this page that lies: the picture would look current. The
   * first option is chosen instead, which is also what makes the page useful
   * with no query string at all.
   */
  useEffect(() => {
    if (summaries.length === 0) return
    const patch: Record<string, string> = {}
    if (!services.includes(service)) patch.service = services[0] ?? ''
    if (patch.service !== undefined || !profileTypes.includes(profileType)) {
      const scoped = patch.service
        ? summaries.filter((entry) => entry.service === patch.service)
        : summaries.filter((entry) => entry.service === service)
      const types = [...new Set(scoped.map((entry) => entry.profile_type))].sort()
      if (!types.includes(profileType)) patch.type = types[0] ?? ''
    }
    if (patch.service !== undefined || patch.type !== undefined || !sampleTypes.includes(sampleType)) {
      const scoped = summaries.filter(
        (entry) =>
          entry.service === (patch.service ?? service) &&
          entry.profile_type === (patch.type ?? profileType),
      )
      const kinds = [...new Set(scoped.map((entry) => entry.sample_type))].sort()
      if (!kinds.includes(sampleType)) patch.sample_type = kinds[0] ?? ''
    }
    if (Object.keys(patch).length > 0) setParam(patch)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [summaries, services, profileTypes, sampleTypes, service, profileType, sampleType])

  const ready = service !== '' && profileType !== '' && sampleType !== ''

  const graph = useResource<Flamegraph | null>(
    (signal) =>
      ready
        ? getFlamegraph(
            { ...resolveWindow(), service, type: profileType, sample_type: sampleType },
            signal,
          )
        : Promise.resolve(null),
    [service, profileType, sampleType, range.id, env],
    refresh.ms,
  )

  const rows = graph.data?.rows ?? null
  const tree = useMemo(() => buildFlameTree(rows), [rows])
  const functions = useMemo(() => topFunctions(rows), [rows])

  // The API's own total, not the sum of the rows it sent: the tail is cut by
  // the row limit, and a share against the rows would inflate every frame.
  const total = graph.data?.total ?? 0
  const unit = graph.data?.unit ?? ''

  const selected = useMemo(
    () =>
      summaries.find(
        (entry) =>
          entry.service === service &&
          entry.profile_type === profileType &&
          entry.sample_type === sampleType,
      ) ?? null,
    [summaries, service, profileType, sampleType],
  )

  const columns = useMemo<Column<FunctionStat>[]>(
    () => [
      {
        key: 'name',
        header: 'Function',
        render: (row) => {
          const { name, location } = splitFrame(row.name)
          return (
            <span className="profile-frame" title={row.name}>
              <span className="profile-frame-name">{name}</span>
              {location && <span className="profile-frame-location">{location}</span>}
            </span>
          )
        },
      },
      {
        key: 'self',
        header: 'Self',
        align: 'right',
        numeric: true,
        render: (row) => formatProfileValue(row.self, unit),
        compare: (a, b) => a.self - b.self,
      },
      {
        key: 'self_share',
        header: 'Self %',
        align: 'right',
        numeric: true,
        render: (row) => formatPercent(shareOf(row.self, total)),
        compare: (a, b) => a.self - b.self,
      },
      {
        key: 'total',
        header: 'Total',
        align: 'right',
        numeric: true,
        render: (row) => formatProfileValue(row.total, unit),
        compare: (a, b) => a.total - b.total,
      },
    ],
    [unit, total],
  )

  return (
    <div className="page">
      <PageHeader
        title="Profiles"
        meta="Where the CPU, the allocations and the blocked time actually went."
      />

      <Panel
        title="Profile"
        actions={
          selected ? (
            <span className="profile-meta">
              <Pill>{selected.environment || 'all environments'}</Pill>
              <Pill title="What one sample counts">{selected.unit || 'count'}</Pill>
              <Pill title="The most recent profile in this window">
                {formatRelative(selected.last_seen)}
              </Pill>
            </span>
          ) : null
        }
      >
        {catalogue.error ? (
          <ErrorState error={catalogue.error} onRetry={catalogue.reload} />
        ) : catalogue.loading ? (
          <Spinner label="Reading the catalogue" />
        ) : summaries.length === 0 ? (
          <EmptyState
            title="No profiles in this window"
            hint="Post a pprof file to /api/v1/ingest/profiles?service=…&type=cpu, or widen the range."
          />
        ) : (
          <div className="profile-controls">
            <label className="profile-field">
              <span>Service</span>
              <select value={service} onChange={(e) => setParam({ service: e.target.value })}>
                {services.map((name) => (
                  <option key={name} value={name}>
                    {name}
                  </option>
                ))}
              </select>
            </label>

            <label className="profile-field">
              <span>Profile</span>
              <select value={profileType} onChange={(e) => setParam({ type: e.target.value })}>
                {profileTypes.map((name) => (
                  <option key={name} value={name}>
                    {name}
                  </option>
                ))}
              </select>
            </label>

            {/* A heap profile carries four of these and summing two of them is
                meaningless, so the sample type is a choice and never a default. */}
            <label className="profile-field">
              <span>Measurement</span>
              <select
                value={sampleType}
                onChange={(e) => setParam({ sample_type: e.target.value })}
              >
                {sampleTypes.map((name) => (
                  <option key={name} value={name}>
                    {name}
                  </option>
                ))}
              </select>
            </label>

            {selected && (
              <span className="profile-samples">{formatCount(selected.samples)} samples</span>
            )}
          </div>
        )}
      </Panel>

      {summaries.length > 0 && (
        <>
          <Panel
            title="Flamegraph"
            subtitle="Width is the share of the profile. Click a frame to zoom into it."
          >
            {graph.error ? (
              <ErrorState error={graph.error} onRetry={graph.reload} />
            ) : graph.loading ? (
              <Spinner label="Building the tree" />
            ) : total <= 0 ? (
              <EmptyState
                title="Nothing sampled"
                hint="This profile type has no samples in the window. Try another measurement."
              />
            ) : (
              <>
                {graph.data?.truncated && (
                  <p className="profile-note">
                    Showing the {formatCount(graph.data.shown)} heaviest stacks of{' '}
                    {formatProfileValue(total, unit)}. Percentages are against the whole profile, so
                    the frames below do not add up to it.
                  </p>
                )}
                <FlameGraph root={tree} total={total} unit={unit} />
              </>
            )}
          </Panel>

          <Panel
            title="Top functions"
            subtitle="Ranked by what each frame did itself, not by what it called."
          >
            {graph.loading ? (
              <Spinner label="Ranking" />
            ) : functions.length === 0 ? (
              <EmptyState title="Nothing to rank" hint="The profile has no samples in this window." />
            ) : (
              <DataTable
                columns={columns}
                rows={functions}
                rowKey={(row) => row.name}
                caption="Functions ranked by self time"
              />
            )}
          </Panel>
        </>
      )}
    </div>
  )
}
