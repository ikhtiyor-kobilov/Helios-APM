import { useEffect, useState } from 'react'

import { getRUMApps, getRUMOverview } from '../lib/api'
import type { RUMPage, VitalRating, Vitals } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { Select } from '../ui/Select'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat } from '../ui/primitives'
import type { Health } from '../lib/health'
import { formatCount, formatPercent, formatRelative } from '../lib/format'
import './rum.css'

/*
 * What the people using a site waited for.
 *
 * Every other page measures the servers. A server that answers in 80ms can
 * still sit behind a page that takes six seconds to become usable — a heavy
 * bundle, a layout that jumps, a click that does nothing for half a second —
 * and none of that is in a backend span. The browser agent measures it where
 * it happens and files each page view as a span of the site's service, so this
 * page and the service page are the same data read two ways.
 *
 * The vitals are Google's, at the 75th percentile, graded with Google's
 * thresholds: the numbers a front-end team is already judged by.
 */

const TONE: Record<VitalRating, Health> = { good: 'ok', 'needs-improvement': 'warn', poor: 'error' }

export function RealUsers() {
  const t = useT()
  const { refresh } = useQueryState()
  const resolveWindow = useWindowResolver()
  const [app, setApp] = useState<string | null>(null)

  const apps = useResource((signal) => getRUMApps({ ...resolveWindow() }, signal), [resolveWindow], refresh.ms)
  const list = apps.data?.apps ?? []
  const selected = app ?? list[0]?.service ?? null

  useEffect(() => {
    if (app && list.length > 0 && !list.some((a) => a.service === app)) setApp(null)
  }, [app, list])

  const overview = useResource(
    (signal) =>
      selected ? getRUMOverview(selected, { ...resolveWindow() }, signal) : Promise.resolve({ overview: null }),
    [resolveWindow, selected],
    refresh.ms,
  )
  const data = overview.data?.overview ?? null

  return (
    <section className="page">
      <PageHeader
        title={t('rum.title')}
        meta={t('rum.subtitle')}
        actions={
          list.length > 1 && selected ? (
            <Select
              label={t('rum.app')}
              value={selected}
              onChange={setApp}
              options={list.map((a) => ({ value: a.service, label: a.service }))}
            />
          ) : undefined
        }
      />

      {apps.error ? (
        <ErrorState error={apps.error} onRetry={apps.reload} />
      ) : apps.loading && list.length === 0 ? (
        <Spinner label={t('rum.loading')} />
      ) : list.length === 0 ? (
        <Panel title={t('rum.none')}>
          <p className="rum-hint">{t('rum.none.hint')}</p>
          <Snippet />
        </Panel>
      ) : !data ? (
        overview.error ? (
          <ErrorState error={overview.error} />
        ) : (
          <Spinner label={t('rum.loading')} />
        )
      ) : (
        <>
          <div className="rum-stats">
            <VitalStat name="lcp" label={t('rum.vital.lcp')} vitals={data.vitals} value={ms(data.vitals.lcp_ms)} />
            <VitalStat name="inp" label={t('rum.vital.inp')} vitals={data.vitals} value={ms(data.vitals.inp_ms)} />
            <VitalStat name="cls" label={t('rum.vital.cls')} vitals={data.vitals} value={cls(data.vitals.cls)} />
            <VitalStat name="fcp" label={t('rum.vital.fcp')} vitals={data.vitals} value={ms(data.vitals.fcp_ms)} />
            <VitalStat name="ttfb" label={t('rum.vital.ttfb')} vitals={data.vitals} value={ms(data.vitals.ttfb_ms)} />
            <Stat
              label={t('rum.load')}
              value={ms(data.vitals.load_p75_ms)}
              hint={t('rum.load.hint', { p50: ms(data.vitals.load_p50_ms) })}
            />
            <Stat
              label={t('rum.views')}
              value={formatCount(data.views)}
              hint={t('rum.sessions', { n: formatCount(data.sessions) })}
            />
            <Stat
              label={t('rum.broken')}
              value={formatPercent(data.error_rate)}
              hint={t('rum.broken.hint')}
              tone={data.error_rate > 0.05 ? 'error' : data.error_rate > 0.01 ? 'warn' : undefined}
            />
          </div>

          <Panel title={t('rum.pages')} subtitle={t('rum.pages.hint')} flush>
            {data.pages.length === 0 ? (
              <EmptyState title={t('rum.pages.none')} />
            ) : (
              <div className="rum-scroll">
                <table className="rum-table">
                  <caption className="sr-only">{t('rum.pages')}</caption>
                  <thead>
                    <tr>
                      <th scope="col">{t('rum.column.page')}</th>
                      <th scope="col" className="num">
                        {t('rum.column.views')}
                      </th>
                      <th scope="col" className="num">
                        {t('rum.column.broken')}
                      </th>
                      <th scope="col" className="num">
                        {t('rum.column.load')}
                      </th>
                      <th scope="col" className="num">
                        LCP
                      </th>
                      <th scope="col" className="num">
                        INP
                      </th>
                      <th scope="col" className="num">
                        CLS
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.pages.map((page) => (
                      <PageRow key={page.page} page={page} />
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>

          <div className="rum-columns">
            <Panel title={t('rum.errors')} subtitle={t('rum.errors.hint')}>
              {data.errors.length === 0 ? (
                <EmptyState title={t('rum.errors.none')} />
              ) : (
                <ol className="rum-errors">
                  {data.errors.map((e) => (
                    <li key={`${e.type}|${e.message}`}>
                      <span className="rum-error-type">{e.type || 'Error'}</span>
                      <span className="rum-error-message">{e.message}</span>
                      <span className="rum-error-meta">
                        {t('rum.errors.meta', {
                          count: formatCount(e.count),
                          sessions: formatCount(e.sessions),
                          page: e.page ?? '',
                          when: formatRelative(e.last_seen),
                        })}
                      </span>
                    </li>
                  ))}
                </ol>
              )}
            </Panel>
            <Panel title={t('rum.browsers')}>
              {data.browsers.length === 0 ? (
                <EmptyState title={t('rum.browsers.none')} />
              ) : (
                <ul className="rum-browsers">
                  {data.browsers.map((b) => (
                    <li key={`${b.name}-${b.mobile}`}>
                      <span>
                        {b.name}
                        {b.mobile && <span className="rum-mobile">{t('rum.mobile')}</span>}
                      </span>
                      <span className="num">{formatPercent(data.views ? b.views / data.views : 0)}</span>
                      <span className="num rum-faint">LCP {ms(b.lcp_ms)}</span>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          </div>

          <Panel title={t('rum.setup')}>
            <Snippet service={selected ?? undefined} />
          </Panel>
        </>
      )}
    </section>
  )
}

function ms(value: number): string {
  if (!value) return '—'
  return value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${Math.round(value)} ms`
}

function cls(value: number): string {
  return value ? value.toFixed(3) : '—'
}

function VitalStat({ name, label, vitals, value }: { name: string; label: string; vitals: Vitals; value: string }) {
  const t = useT()
  const rating = vitals.ratings?.[name]
  return (
    <Stat
      label={label}
      value={value}
      hint={rating ? t(`rum.rating.${rating}`) : t('rum.rating.none')}
      tone={rating ? TONE[rating] : undefined}
    />
  )
}

function rated(rating: VitalRating | undefined): string {
  return rating ? `num rum-${rating}` : 'num'
}

function PageRow({ page }: { page: RUMPage }) {
  const r = page.vitals.ratings ?? {}
  return (
    <tr>
      <th scope="row" className="rum-page" title={page.page}>
        {page.page}
      </th>
      <td className="num">{formatCount(page.views)}</td>
      <td className={page.error_views > 0 ? 'num cell-bad' : 'num'}>{formatPercent(page.error_rate)}</td>
      <td className="num">{ms(page.vitals.load_p75_ms)}</td>
      <td className={rated(r.lcp)}>{ms(page.vitals.lcp_ms)}</td>
      <td className={rated(r.inp)}>{ms(page.vitals.inp_ms)}</td>
      <td className={rated(r.cls)}>{cls(page.vitals.cls)}</td>
    </tr>
  )
}

/** The one line a site needs. The endpoint is this host's OTLP/HTTP port,
 *  which is right for a same-host install and a placeholder otherwise. */
function Snippet({ service }: { service?: string }) {
  const t = useT()
  const endpoint = `${location.protocol}//${location.hostname}:4318`
  const code = `<script src="${location.origin}/rum.js" defer
  data-endpoint="${endpoint}"
  data-service="${service ?? 'my-site'}"
  data-env="production"></script>`
  return (
    <div className="rum-snippet">
      <p className="rum-hint">{t('rum.setup.hint')}</p>
      <pre>{code}</pre>
      <p className="rum-hint">{t('rum.setup.origins')}</p>
    </div>
  )
}
