import { useState } from 'react'
import type { FormEvent } from 'react'
import { Link } from 'react-router'

import { ApiError, createSynthetic, deleteSynthetic, getSynthetics, runSynthetic } from '../lib/api'
import type { SyntheticCheck } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import { formatRelative } from '../lib/format'
import './synthetics.css'

/*
 * Checks that ask an endpoint a question on a timer.
 *
 * Every other page waits for traffic, and at three in the morning there is
 * none: "is checkout up" has no answer until the first customer finds out.
 * A check is that first customer, on a schedule. Its runs are spans under a
 * service, so a failing check is an error rate on the service page, an SLO
 * that burns and a rule that fires — this page is only where they are defined
 * and where the latest answer is read at a glance.
 */

const EMPTY_FORM = { name: '', url: '', interval: '60', expectStatus: '', expectBody: '', service: '' }

export function Synthetics() {
  const t = useT()
  const { can } = useAuth()
  const { refresh } = useQueryState()
  const confirm = useConfirm()
  const toast = useToast()
  const [form, setForm] = useState(EMPTY_FORM)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState<number | null>(null)

  const loaded = useResource((signal) => getSynthetics(signal), [], refresh.ms)
  const checks = loaded.data?.checks ?? []
  const admin = can('settings:write')

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setError(null)
    try {
      await createSynthetic({
        name: form.name,
        url: form.url,
        interval_seconds: Number(form.interval) || 60,
        expect_status: form.expectStatus ? Number(form.expectStatus) : undefined,
        expect_body: form.expectBody || undefined,
        service: form.service || undefined,
        enabled: true,
      })
      setForm(EMPTY_FORM)
      loaded.reload()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('synthetics.createFailed'))
    }
  }

  async function onRun(check: SyntheticCheck) {
    setBusy(check.id)
    try {
      const result = await runSynthetic(check.id)
      if (result.ok) toast.ok(t('synthetics.ran.ok', { name: check.name, ms: String(result.duration_ms) }))
      else toast.error(t('synthetics.ran.failed', { name: check.name, error: result.error ?? '' }))
      loaded.reload()
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('synthetics.runFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function onDelete(check: SyntheticCheck) {
    const yes = await confirm({
      title: t('synthetics.delete.title', { name: check.name }),
      body: t('synthetics.delete.body'),
      confirmLabel: t('synthetics.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteSynthetic(check.id)
      loaded.reload()
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('synthetics.deleteFailed'))
    }
  }

  return (
    <section className="page">
      <PageHeader title={t('synthetics.title')} meta={t('synthetics.subtitle')} />

      <Panel title={t('synthetics.list')} flush>
        {loaded.error ? (
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        ) : loaded.loading && checks.length === 0 ? (
          <Spinner label={t('synthetics.loading')} />
        ) : checks.length === 0 ? (
          <EmptyState title={t('synthetics.none')} hint={t('synthetics.none.hint')} />
        ) : (
          <div className="synthetics-scroll">
            <table className="synthetics-table">
              <caption className="sr-only">{t('synthetics.list')}</caption>
              <thead>
                <tr>
                  <th scope="col">{t('synthetics.column.check')}</th>
                  <th scope="col">{t('synthetics.column.state')}</th>
                  <th scope="col" className="num">
                    {t('synthetics.column.took')}
                  </th>
                  <th scope="col" className="num">
                    {t('synthetics.column.last')}
                  </th>
                  <th scope="col">{t('synthetics.column.service')}</th>
                  {admin && (
                    <th scope="col">
                      <span className="sr-only">{t('synthetics.column.actions')}</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {checks.map((check) => (
                  <tr key={check.id}>
                    <th scope="row">
                      <span className="synthetics-name">{check.name}</span>
                      <span className="synthetics-url" title={check.url}>
                        {check.method} {check.url} · {t('synthetics.every', { s: String(check.interval_seconds) })}
                      </span>
                    </th>
                    <td>
                      <State check={check} />
                    </td>
                    <td className="num">{check.last ? `${check.last.duration_ms} ms` : '—'}</td>
                    <td className="num">{check.last ? formatRelative(check.last.at) : '—'}</td>
                    <td>
                      <Link to={`/services/${encodeURIComponent(check.service)}`}>{check.service}</Link>
                    </td>
                    {admin && (
                      <td className="synthetics-actions">
                        <button
                          type="button"
                          className="button"
                          disabled={busy !== null}
                          onClick={() => void onRun(check)}
                          aria-label={t('synthetics.runNamed', { name: check.name })}
                        >
                          {busy === check.id ? t('synthetics.running') : t('synthetics.run')}
                        </button>
                        <button
                          type="button"
                          className="button button-danger"
                          onClick={() => void onDelete(check)}
                          aria-label={t('synthetics.deleteNamed', { name: check.name })}
                        >
                          {t('synthetics.delete')}
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      {admin && (
        <Panel title={t('synthetics.add')} subtitle={t('synthetics.add.hint')}>
          <form className="synthetics-form" onSubmit={onCreate}>
            {error && (
              <p className="synthetics-error" role="alert">
                {error}
              </p>
            )}
            <label htmlFor="syn-name">{t('synthetics.field.name')}</label>
            <input
              id="syn-name"
              required
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
            <label htmlFor="syn-url">{t('synthetics.field.url')}</label>
            <input
              id="syn-url"
              type="url"
              required
              placeholder="https://shop.example.com/health"
              value={form.url}
              onChange={(e) => setForm({ ...form, url: e.target.value })}
            />
            <label htmlFor="syn-interval">{t('synthetics.field.interval')}</label>
            <input
              id="syn-interval"
              type="number"
              min={30}
              max={3600}
              value={form.interval}
              onChange={(e) => setForm({ ...form, interval: e.target.value })}
            />
            <label htmlFor="syn-status">{t('synthetics.field.status')}</label>
            <input
              id="syn-status"
              type="number"
              min={100}
              max={599}
              placeholder={t('synthetics.field.status.placeholder')}
              value={form.expectStatus}
              onChange={(e) => setForm({ ...form, expectStatus: e.target.value })}
            />
            <label htmlFor="syn-body">{t('synthetics.field.body')}</label>
            <input
              id="syn-body"
              maxLength={256}
              value={form.expectBody}
              onChange={(e) => setForm({ ...form, expectBody: e.target.value })}
            />
            <label htmlFor="syn-service">{t('synthetics.field.service')}</label>
            <input
              id="syn-service"
              placeholder="synthetic"
              value={form.service}
              onChange={(e) => setForm({ ...form, service: e.target.value })}
            />
            <div className="synthetics-submit">
              <button type="submit" className="button button-primary">
                {t('synthetics.add.submit')}
              </button>
            </div>
          </form>
        </Panel>
      )}
    </section>
  )
}

function State({ check }: { check: SyntheticCheck }) {
  const t = useT()
  if (!check.enabled) return <span className="synthetics-state state-off">{t('synthetics.state.off')}</span>
  if (!check.last) return <span className="synthetics-state state-pending">{t('synthetics.state.pending')}</span>
  if (check.last.ok) return <span className="synthetics-state state-up">{t('synthetics.state.up')}</span>
  return (
    <span className="synthetics-state state-down" title={check.last.error}>
      {t('synthetics.state.down')}
      {check.last.error && <span className="synthetics-why">{check.last.error}</span>}
    </span>
  )
}
