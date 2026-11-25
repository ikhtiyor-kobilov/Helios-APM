import { useState } from 'react'
import { Link, useLocation } from 'react-router'

import { getResources } from '../lib/api'
import type { ResourceFinding, ServiceResources } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatBytes, formatCount, formatDecimal } from '../lib/format'
import type { Health } from '../lib/health'
import './resources.css'

/*
 * What each service holds of its machine, why, and what to change.
 *
 * "It uses 3.8 GB" is a number nobody can act on, because a runtime with a heap
 * grows to whatever it is allowed before it works hard to collect. The bar is
 * the answer to that: what the service needs (what survives a collection),
 * what it holds, and what it may hold, on one line. A service that sends no
 * runtime metrics still gets the last two, and its chip says why the first is
 * missing.
 *
 * Calm services are folded away: this page is opened to find what to change,
 * and on a healthy estate most of the list is not that.
 */

/** Below this a leak or a size cannot be judged: internal/intelligence/leak. */
const MIN_JUDGED_MS = 30 * 60 * 1000

/** Something worth knowing is not a health problem: a service with only that is
 *  well, and "idle" would claim it has no traffic. */
const HEALTH_OF: Record<string, Health> = { critical: 'critical', warning: 'warn', info: 'ok' }

/** What survives a collection, added up over the replicas. Only a runtime that
 *  reports its heap can say: a container's lowest memory may be an allocator
 *  keeping what it no longer uses, and calling that "needed" would be a guess. */
function neededBytes(service: ServiceResources): number | undefined {
  const known = (service.processes ?? [])
    .map((process) => process.heap?.floors ?? [])
    .filter((floors) => floors.length > 0)
    .map((floors) => Math.max(...floors.map((floor) => floor.bytes)))
  return known.length > 0 ? known.reduce((sum, bytes) => sum + bytes, 0) : undefined
}

function savingOf(service: ServiceResources): number {
  return service.findings.reduce((sum, finding) => sum + (finding.saving_bytes ?? 0), 0)
}

function isUrgent(service: ServiceResources): boolean {
  return service.findings.some((finding) => finding.severity === 'critical' || finding.severity === 'warning')
}

export function Resources() {
  const { t, tn } = useI18n()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [showCalm, setShowCalm] = useState(false)

  const loaded = useResource((signal) => getResources({ ...resolveWindow() }, signal), [range.id, env], refresh.ms)
  const services = loaded.data?.services ?? []
  const withFindings = services.filter((service) => service.findings.length > 0)
  const calm = services.filter((service) => service.findings.length === 0)

  const window = loaded.data?.range
  const tooShort = window ? Date.parse(window.to) - Date.parse(window.from) < MIN_JUDGED_MS : false
  const held = services.reduce((sum, service) => sum + service.memory_bytes, 0)
  const saving = services.reduce((sum, service) => sum + savingOf(service), 0)
  const urgent = services.filter(isUrgent).length

  return (
    <>
      <PageHeader title={t('resources.title')} meta={<span>{range.label.toLowerCase()}</span>} />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('resources.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : services.length === 0 ? (
        <Panel>
          <EmptyState title={t('resources.none')} hint={t('resources.none.hint')} />
        </Panel>
      ) : (
        <>
          <div className="stat-row" data-testid="resources-stats">
            <Stat label={t('resources.stat.services')} value={formatCount(services.length)} hint={t('resources.stat.services.hint')} />
            <Stat label={t('resources.stat.memory')} value={formatBytes(held)} hint={t('resources.stat.memory.hint')} />
            <Stat label={t('resources.stat.saving')} value={formatBytes(saving)} hint={t('resources.stat.saving.hint')} tone={saving > 0 ? 'ok' : undefined} />
            <Stat
              label={t('resources.stat.attention')}
              value={formatCount(urgent)}
              hint={t('resources.stat.attention.hint')}
              tone={urgent > 0 ? 'critical' : 'ok'}
            />
          </div>

          {tooShort && <p className="resources-note resources-note-warn">{t('resources.shortWindow')}</p>}
          <p className="resources-note">{t('resources.limits')}</p>

          <div className="resources-list">
            {withFindings.map((service) => (
              <ServiceCard key={service.service} service={service} />
            ))}
            {calm.length > 0 && !showCalm && (
              <button type="button" className="button resources-more" onClick={() => setShowCalm(true)}>
                {tn('resources.calm', calm.length)}
              </button>
            )}
            {showCalm && calm.map((service) => <ServiceCard key={service.service} service={service} />)}
          </div>
        </>
      )}
    </>
  )
}

function ServiceCard({ service }: { service: ServiceResources }) {
  const { t, tn } = useI18n()
  const { search } = useLocation()
  const worst = service.findings[0]?.severity

  return (
    <article className="resource-card">
      <header className="resource-card-head">
        <StatusDot health={worst ? (HEALTH_OF[worst] ?? 'ok') : 'ok'} />
        <h3 className="resource-card-name">
          <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(service.service)}`, search }}>
            {service.service}
          </Link>
        </h3>
        {service.language && <span className="resource-chip">{service.language}</span>}
        <span
          className={`resource-chip resource-chip-${service.depth}`}
          title={t(`resources.depth.${service.depth}.hint`)}
        >
          {t(`resources.depth.${service.depth}`)}
        </span>
        <span className="resource-card-meta">
          {tn('resources.replicas', service.replicas)}
          {service.cpu_cores ? ` · ${t('resources.cpu', { cores: formatDecimal(service.cpu_cores, 2) })}` : ''}
        </span>
      </header>
      <MemoryBar service={service} />
      {service.findings.length > 0 && (
        <ul className="resource-findings">
          {service.findings.map((finding) => (
            <Finding key={finding.code} finding={finding} />
          ))}
        </ul>
      )}
    </article>
  )
}

/** Needs, holds and may hold, on one line. Without a limit the bar is measured
 *  against what is held, and says that there is none. */
function MemoryBar({ service }: { service: ServiceResources }) {
  const t = useT()
  const holds = service.memory_bytes
  const limit = service.memory_limit_bytes ?? 0
  const needs = neededBytes(service)
  const scale = Math.max(limit, holds, needs ?? 0, 1)
  const share = (bytes: number) => `${Math.min((bytes / scale) * 100, 100)}%`

  const words = { needs: formatBytes(needs ?? 0), holds: formatBytes(holds), limit: formatBytes(limit) }
  const label =
    needs !== undefined && limit > 0
      ? t('resources.bar.full', words)
      : needs !== undefined
        ? t('resources.bar.noLimitLabel', words)
        : limit > 0
          ? t('resources.bar.noNeeds', words)
          : t('resources.bar.holdsOnly', words)

  return (
    <div className="resource-bar-wrap">
      <div className="resource-bar" role="img" aria-label={label}>
        <i className="resource-bar-holds" style={{ width: share(holds) }} />
        {needs !== undefined && <i className="resource-bar-needs" style={{ width: share(needs) }} />}
      </div>
      <dl className="resource-bar-legend">
        {needs !== undefined && (
          <div>
            <dt className="resource-legend-needs">{t('resources.bar.needs')}</dt>
            <dd className="num">{words.needs}</dd>
          </div>
        )}
        <div>
          <dt className="resource-legend-holds">{t('resources.bar.holds')}</dt>
          <dd className="num">{words.holds}</dd>
        </div>
        <div>
          <dt>{t('resources.bar.limit')}</dt>
          <dd className="num">{limit > 0 ? words.limit : t('resources.bar.noLimit')}</dd>
        </div>
      </dl>
    </div>
  )
}

function Finding({ finding }: { finding: ResourceFinding }) {
  const { t, tn } = useI18n()
  const say = useSay()
  return (
    <li className={`resource-finding resource-finding-${finding.severity}`}>
      <p className="resource-finding-what">
        <span className="resource-severity">{t(`resources.severity.${finding.severity}`)}</span>
        <span>
          {say(finding.summary_phrase, finding.summary)}
          {finding.others ? ` (${tn('resources.others', finding.others)})` : ''}
        </span>
      </p>
      <p className="resource-finding-fix">
        <strong>{t('resources.fix')}:</strong> {say(finding.fix_phrase, finding.fix)}
        {finding.saving_bytes ? (
          <span className="resource-saving">{t('resources.saving', { bytes: formatBytes(finding.saving_bytes) })}</span>
        ) : null}
      </p>
    </li>
  )
}
