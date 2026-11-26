import { useState } from 'react'

import { getServiceProfiles } from '../lib/api'
import type { ProfileKind } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { Select } from '../ui/Select'
import { formatBytes, formatCount, formatDurationNs, formatPercent } from '../lib/format'

/*
 * Where a service spends its CPU and its memory, from the pprof files it
 * sends (POST /api/v1/ingest/profiles).
 *
 * Two lists, because they answer two questions. Functions by their own value
 * is the code that ran; by their total it is the call path that led there.
 * Lines are the leaf frames with their file and line: a hot function says
 * which of its lines is hot.
 */

interface Props {
  service: string
  refreshMs: number
}

const kindKey = (kind: { profile_type: string; sample_type: string }) => `${kind.profile_type}/${kind.sample_type}`

/** A profile value in its own unit: CPU time as a duration, memory as bytes,
 *  anything else as a count with its unit. */
export function formatProfileValue(value: number, unit: string | undefined): string {
  switch (unit) {
    case 'nanoseconds':
      return formatDurationNs(value)
    case 'bytes':
      return formatBytes(value)
    case 'count':
    case undefined:
    case '':
      return formatCount(value)
  }
  return `${formatCount(value)} ${unit}`
}

export function Profiles({ service, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const [picked, setPicked] = useState('')

  const [profileType, sampleType] = picked ? picked.split('/') : ['', '']
  const loaded = useResource(
    (signal) =>
      getServiceProfiles(
        service,
        { ...resolveWindow(), ...(profileType ? { type: profileType, sample_type: sampleType } : {}) },
        signal,
      ),
    [resolveWindow, service, picked],
    refreshMs,
  )

  const data = loaded.data
  const kinds: ProfileKind[] = data?.kinds ?? []
  const share = (value: number) => (data && data.total > 0 ? formatPercent(value / data.total) : '—')
  const value = (v: number) => formatProfileValue(v, data?.unit)

  let body
  if (loaded.loading && !data) {
    body = <Spinner label={t('profiles.loading')} />
  } else if (loaded.error && !data) {
    body = <ErrorState error={loaded.error} />
  } else if (kinds.length === 0) {
    body = <EmptyState title={t('profiles.none')} hint={t('profiles.none.hint', { service })} />
  } else {
    body = (
      <div className="profiles">
        <div className="profiles-head">
          <Select
            label={t('profiles.kind')}
            value={data?.profile_type ? kindKey({ profile_type: data.profile_type, sample_type: data.sample_type ?? '' }) : ''}
            options={kinds.map((kind) => ({ value: kindKey(kind), label: `${kind.profile_type} · ${kind.sample_type}` }))}
            onChange={setPicked}
          />
          <span className="cell-sub">
            {t('profiles.total', {
              value: value(data?.total ?? 0),
              profiles: kinds.find((k) => k.profile_type === data?.profile_type && k.sample_type === data?.sample_type)?.profiles ?? 0,
            })}
          </span>
        </div>

        <h3 className="profiles-subtitle">{t('profiles.functions')}</h3>
        <div className="instances-scroll">
          <table className="instances-table">
            <thead>
              <tr>
                <th scope="col">{t('profiles.column.function')}</th>
                <th scope="col" className="num">
                  {t('profiles.column.self')}
                </th>
                <th scope="col" className="num">
                  {t('profiles.column.total')}
                </th>
              </tr>
            </thead>
            <tbody>
              {(data?.functions ?? []).map((fn) => (
                <tr key={fn.function}>
                  <td className="mono">{fn.function}</td>
                  <td className="num">
                    {share(fn.self)} <span className="cell-sub">{value(fn.self)}</span>
                  </td>
                  <td className="num">
                    {share(fn.total)} <span className="cell-sub">{value(fn.total)}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <h3 className="profiles-subtitle">{t('profiles.lines')}</h3>
        <div className="instances-scroll">
          <table className="instances-table">
            <thead>
              <tr>
                <th scope="col">{t('profiles.column.location')}</th>
                <th scope="col">{t('profiles.column.function')}</th>
                <th scope="col" className="num">
                  {t('profiles.column.self')}
                </th>
              </tr>
            </thead>
            <tbody>
              {(data?.lines ?? []).map((line) => (
                <tr key={`${line.function}\t${line.location}`}>
                  <td className="mono">{line.location || '—'}</td>
                  <td className="mono">{line.function}</td>
                  <td className="num">
                    {share(line.self)} <span className="cell-sub">{value(line.self)}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    )
  }

  return (
    <Panel title={t('profiles.title')} subtitle={t('profiles.hint')} flush>
      {body}
    </Panel>
  )
}
