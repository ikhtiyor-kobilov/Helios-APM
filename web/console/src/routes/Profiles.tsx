import { useEffect, useMemo } from 'react'
import { useSearchParams } from 'react-router'

import { getFlamegraph, getProfileTypes } from '../lib/api'
import type { Flamegraph, ProfileTypeSummary, TimeRangeJSON } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { FlameGraph } from '../profile/FlameGraph'
import { ProfilingSetup } from '../profile/ProfilingSetup'
import { buildFlameTree, formatProfileValue, shareOf, splitFrame, topFunctions } from '../profile/flame'
import type { FunctionStat } from '../profile/flame'
import { DataTable } from '../ui/DataTable'
import { SelectField } from '../ui/Field'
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

/*
 * What the pickers are actually offering.
 *
 * These are pprof's own names, and the page showed them raw: a profile type of
 * `mutex` and a measurement of `alloc_objects` mean something exact to
 * somebody who has read the runtime's profiling docs and nothing at all to
 * anybody else — and choosing the wrong one of `alloc_space` and `inuse_space`
 * is the difference between "what has this process ever allocated" and "what
 * is it holding now".
 *
 * The names are an allow-list rather than a `t()` call on whatever arrived,
 * because a missing key renders as the key: an exporter sending its own
 * profile type would put `profiles.type.sampled_cpu.hint` on the screen. An
 * unknown name gets no second line, which is what it had before.
 */
const EXPLAINED_TYPES = ['cpu', 'heap', 'allocs', 'goroutine', 'mutex', 'block', 'threadcreate']

const EXPLAINED_MEASUREMENTS = [
  'cpu',
  'samples',
  'alloc_objects',
  'alloc_space',
  'inuse_objects',
  'inuse_space',
  'contentions',
  'delay',
  'goroutine',
]

/** The one-line explanation for a name, or nothing when it is not one of
 *  pprof's own. Exported for the test, which is the only place the allow-list
 *  and the catalogue can be checked against each other. */
export function explain(
  t: (key: string) => string,
  known: string[],
  stem: string,
  name: string,
): string | undefined {
  return known.includes(name) ? t(`profiles.${stem}.${name}.hint`) : undefined
}

export function Profiles() {
  const t = useT()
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
        header: t('profiles.column.function'),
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
        header: t('profiles.column.self'),
        align: 'right',
        numeric: true,
        render: (row) => formatProfileValue(row.self, unit),
        compare: (a, b) => a.self - b.self,
      },
      {
        key: 'self_share',
        header: t('profiles.column.selfShare'),
        align: 'right',
        numeric: true,
        render: (row) => formatPercent(shareOf(row.self, total)),
        compare: (a, b) => a.self - b.self,
      },
      {
        key: 'total',
        header: t('profiles.column.total'),
        align: 'right',
        numeric: true,
        render: (row) => formatProfileValue(row.total, unit),
        compare: (a, b) => a.total - b.total,
      },
    ],
    [unit, total, t],
  )

  return (
    <div className="page">
      <PageHeader
        title={t('profiles.title')}
        meta={t('profiles.meta')}
      />

      <Panel
        title={t('profiles.panel')}
        actions={
          selected ? (
            <span className="profile-meta">
              <Pill>{selected.environment || t('profiles.allEnvironments')}</Pill>
              <Pill title={t('profiles.unit.hint')}>
                {selected.unit || t('profiles.unit.default')}
              </Pill>
              <Pill title={t('profiles.latest.hint')}>
                {formatRelative(selected.last_seen)}
              </Pill>
            </span>
          ) : null
        }
      >
        {catalogue.error ? (
          <ErrorState error={catalogue.error} onRetry={catalogue.reload} />
        ) : catalogue.loading ? (
          <Spinner label={t('profiles.loading')} />
        ) : summaries.length === 0 ? (
          <>
            <EmptyState
              title={t('profiles.empty.title')}
              hint={t('profiles.empty.hint')}
            />
            <ProfilingSetup />
          </>
        ) : (
          <div className="profile-controls">
            <SelectField
              layout="stacked"
              className="profile-field"
              label={t('common.service')}
              value={service}
              onChange={(value) => setParam({ service: value })}
              options={services.map((name) => ({ value: name, label: name }))}
            />

            <SelectField
              layout="stacked"
              className="profile-field"
              label={t('profiles.type')}
              value={profileType}
              onChange={(value) => setParam({ type: value })}
              options={profileTypes.map((name) => ({
                value: name,
                label: name,
                hint: explain(t, EXPLAINED_TYPES, 'type', name),
              }))}
            />

            {/* A heap profile carries four of these and summing two of them is
                meaningless, so the sample type is a choice and never a default. */}
            <SelectField
              layout="stacked"
              className="profile-field"
              label={t('profiles.measurement')}
              value={sampleType}
              onChange={(value) => setParam({ sample_type: value })}
              options={sampleTypes.map((name) => ({
                value: name,
                label: name,
                hint: explain(t, EXPLAINED_MEASUREMENTS, 'measurement', name),
              }))}
            />

            {selected && (
              <span className="profile-samples">
                {t('profiles.samples', { count: formatCount(selected.samples) })}
              </span>
            )}
          </div>
        )}
      </Panel>

      {summaries.length > 0 && (
        <>
          <Panel
            title={t('profiles.flame')}
            subtitle={t('profiles.flame.hint')}
          >
            {graph.error ? (
              <ErrorState error={graph.error} onRetry={graph.reload} />
            ) : graph.loading ? (
              <Spinner label={t('profiles.flame.loading')} />
            ) : total <= 0 ? (
              <EmptyState
                title={t('profiles.flame.empty.title')}
                hint={t('profiles.flame.empty.hint')}
              />
            ) : (
              <>
                {graph.data?.truncated && (
                  <p className="profile-note">
                    {t('profiles.truncated', {
                      shown: formatCount(graph.data.shown),
                      total: formatProfileValue(total, unit),
                    })}
                  </p>
                )}
                <FlameGraph root={tree} total={total} unit={unit} />
              </>
            )}
          </Panel>

          <Panel
            title={t('profiles.top')}
            subtitle={t('profiles.top.hint')}
          >
            {graph.loading ? (
              <Spinner label={t('profiles.top.loading')} />
            ) : functions.length === 0 ? (
              <EmptyState
                title={t('profiles.top.empty.title')}
                hint={t('profiles.top.empty.hint')}
              />
            ) : (
              <DataTable
                columns={columns}
                rows={functions}
                rowKey={(row) => row.name}
                caption={t('profiles.caption')}
              />
            )}
          </Panel>

          <details className="profile-connect">
            <summary>{t('profiles.setup.more')}</summary>
            <ProfilingSetup compact />
          </details>
        </>
      )}
    </div>
  )
}
