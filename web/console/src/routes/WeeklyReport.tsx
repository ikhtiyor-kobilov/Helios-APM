import { useState } from 'react'

import { ApiError, getWeeklyReport, sendWeeklyReport } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { useToast } from '../ui/Toast'
import { ErrorState, PageHeader, Panel, Spinner, Stat } from '../ui/primitives'
import { formatCount } from '../lib/format'
import './report.css'

/*
 * The week, written down.
 *
 * This is the same text the Monday message carries, so what an administrator
 * previews here is exactly what the channels receive. Nobody opens a dashboard
 * to find out how last week went; the message is for them, and this page is
 * for checking it before it goes.
 */

export function WeeklyReport() {
  const t = useT()
  const { can } = useAuth()
  const toast = useToast()
  const [sending, setSending] = useState(false)
  const loaded = useResource((signal) => getWeeklyReport(signal), [])
  const data = loaded.data

  async function send() {
    setSending(true)
    try {
      await sendWeeklyReport()
      toast.ok(t('report.sent'))
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('report.sendFailed'))
    } finally {
      setSending(false)
    }
  }

  return (
    <section className="page">
      <PageHeader
        title={t('report.title')}
        meta={data?.scheduled ? t('report.scheduled') : t('report.notScheduled')}
        actions={
          can('settings:write') && data?.scheduled ? (
            <button type="button" className="button button-primary" disabled={sending} onClick={() => void send()}>
              {sending ? t('report.sending') : t('report.sendNow')}
            </button>
          ) : undefined
        }
      />
      {loaded.error ? (
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      ) : !data ? (
        <Spinner label={t('report.loading')} />
      ) : (
        <>
          <div className="report-stats">
            <Stat label={t('report.calls')} value={formatCount(data.report.calls)} />
            <Stat
              label={t('report.worse')}
              value={String(data.report.worse.length)}
              tone={data.report.worse.length > 0 ? 'warn' : undefined}
            />
            <Stat
              label={t('report.incidents')}
              value={String(data.report.incidents.opened)}
              hint={t('report.incidents.hint', {
                open: String(data.report.incidents.still_open),
                mttr: data.report.incidents.mttr_minutes
                  ? `${Math.round(data.report.incidents.mttr_minutes)} min`
                  : '—',
              })}
              tone={data.report.incidents.still_open > 0 ? 'error' : undefined}
            />
            <Stat
              label={t('report.down')}
              value={String(data.report.down.length)}
              tone={data.report.down.length > 0 ? 'error' : undefined}
            />
          </div>
          <Panel title={t('report.message')} subtitle={t('report.message.hint')}>
            <pre className="report-text">{data.text}</pre>
          </Panel>
        </>
      )}
    </section>
  )
}
