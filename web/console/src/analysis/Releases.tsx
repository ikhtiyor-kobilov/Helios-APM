import { useState } from 'react'

import { getReleases } from '../lib/api'
import type { OperationComparison, Release, ReleaseVerdict } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, Panel, Spinner } from '../ui/primitives'
import { Select } from '../ui/Select'
import { formatCount, formatDurationNs, formatPercent, formatRelative } from '../lib/format'
import './analysis.css'

/*
 * One build against another.
 *
 * "Did the deploy make it worse" is asked after every deploy, and the charts
 * above answer it badly: traffic moved between the two builds over minutes,
 * so every line is a blend of both. Grouping by service.version separates
 * them again, and the comparison goes operation by operation because a p95
 * that rose on one endpoint is invisible in the service's average.
 *
 * By default the newest build is measured against the one before it. Either
 * side can be changed, which is how a rollback is checked against the build it
 * replaced.
 */

interface Props {
  service: string
  refreshMs: number
}

/** How many operations the comparison lists. It is read for its worst rows,
 *  and they come first. */
const SHOWN = 8

const VERDICT_TONE: Record<ReleaseVerdict, string> = {
  regressed: 'var(--error)',
  improved: 'var(--ok)',
  unchanged: 'var(--fg-muted)',
  insufficient: 'var(--fg-faint)',
}

export function Releases({ service, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const [picked, setPicked] = useState<{ base: string; target: string } | null>(null)

  const loaded = useResource(
    (signal) => getReleases(service, { ...resolveWindow(), base: picked?.base, target: picked?.target }, signal),
    [resolveWindow, service, picked],
    refreshMs,
  )

  const releases = loaded.data?.releases ?? []
  const comparison = loaded.data?.comparison ?? null
  const options = releases.map((r) => ({ value: r.version, label: versionLabel(r.version, t) }))

  const pick = (side: 'base' | 'target', version: string) => {
    if (!comparison) return
    setPicked({ base: comparison.base, target: comparison.target, [side]: version })
  }

  return (
    <Panel title={t('releases.title')} subtitle={t('releases.hint')}>
      {loaded.loading && releases.length === 0 ? (
        <Spinner label={t('releases.loading')} />
      ) : releases.length === 0 ? (
        <EmptyState title={t('releases.none')} hint={t('releases.none.hint')} />
      ) : (
        <div className="releases">
          <table className="releases-table">
            <caption className="sr-only">{t('releases.caption', { service })}</caption>
            <thead>
              <tr>
                <th scope="col">{t('releases.column.version')}</th>
                <th scope="col" className="num">
                  {t('releases.column.firstSeen')}
                </th>
                <th scope="col" className="num">
                  {t('releases.column.calls')}
                </th>
                <th scope="col" className="num">
                  {t('releases.column.failing')}
                </th>
                <th scope="col" className="num">
                  {t('releases.column.p95')}
                </th>
              </tr>
            </thead>
            <tbody>
              {releases.map((release) => (
                <ReleaseRow key={release.version} release={release} />
              ))}
            </tbody>
          </table>

          {comparison ? (
            <section className="releases-compare" aria-label={t('releases.compare.label')}>
              <div className="releases-pickers">
                <Select
                  label={t('releases.base')}
                  value={comparison.base}
                  onChange={(value) => pick('base', value)}
                  options={options}
                />
                <span aria-hidden="true">→</span>
                <Select
                  label={t('releases.target')}
                  value={comparison.target}
                  onChange={(value) => pick('target', value)}
                  options={options}
                />
                <strong className="releases-verdict" style={{ color: VERDICT_TONE[comparison.verdict] }}>
                  {t(`releases.verdict.${comparison.verdict}`)}
                </strong>
              </div>
              <ul className="releases-operations">
                {comparison.operations.slice(0, SHOWN).map((op) => (
                  <OperationRow key={op.name} op={op} />
                ))}
              </ul>
            </section>
          ) : (
            <p className="releases-faint">{t('releases.single')}</p>
          )}
        </div>
      )}
    </Panel>
  )
}

function versionLabel(version: string, t: (key: string) => string) {
  return version === '' ? t('releases.unversioned') : version
}

function ReleaseRow({ release }: { release: Release }) {
  const t = useT()
  return (
    <tr>
      <th scope="row">{versionLabel(release.version, t)}</th>
      <td className="num">{formatRelative(release.first_seen)}</td>
      <td className="num">{formatCount(release.calls)}</td>
      <td className={release.errors > 0 ? 'num cell-bad' : 'num'}>{formatPercent(release.error_rate)}</td>
      <td className="num">{formatDurationNs(release.latency.p95_ns)}</td>
    </tr>
  )
}

function OperationRow({ op }: { op: OperationComparison }) {
  const t = useT()
  const side = !op.base ? t('releases.op.new') : !op.target ? t('releases.op.gone') : null
  return (
    <li className="releases-op">
      <span className="releases-op-name" title={op.name}>
        {op.name}
      </span>
      <span className="releases-op-verdict" style={{ color: VERDICT_TONE[op.verdict] }}>
        {side ?? t(`releases.verdict.${op.verdict}`)}
      </span>
      {op.reasons && op.reasons.length > 0 && <span className="releases-op-reasons">{op.reasons.join(' · ')}</span>}
    </li>
  )
}
