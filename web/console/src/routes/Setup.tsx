import { useCallback, useEffect, useMemo, useState } from 'react'
import type { CSSProperties, FormEvent } from 'react'
import { Link } from 'react-router'

import {
  ApiError,
  getSetupSnippet,
  getSetupStatus,
  getSetupTargets,
  mintSetupKey,
} from '../lib/api'
import type { SetupInstructions, SetupState, SetupStatus, SetupTarget } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import './setup.css'
import { useT } from '../i18n/I18nProvider'

/*
 * Quick setup: name a service, pick a runtime, get a snippet that already has
 * this instance's endpoint and a real key in it, and watch a panel that says
 * whether it worked.
 *
 * The panel is the point. "Waiting for data" is true of success and of every
 * failure, so it tells a newcomer nothing; the server distinguishes the three
 * usual causes from what the collector actually recorded, and this renders the
 * answer rather than a spinner.
 */

/** How often the status panel asks. Two seconds is fast enough to feel live
 *  while somebody watches, and the query behind it is two indexed reads. */
const POLL_MS = 2000

const TONE: Record<SetupState, string> = {
  connected: 'var(--ok)',
  waiting: 'var(--idle)',
  key_rejected: 'var(--error)',
  payload_rejected: 'var(--warn)',
  // Warning rather than error: the key works, it is being asked to slow down.
  throttled: 'var(--warn)',
  wrong_service: 'var(--warn)',
}

export function Setup() {
  const t = useT()
  const { can } = useAuth()
  const mayMint = can('apikeys:write')

  const [targets, setTargets] = useState<SetupTarget[]>([])
  const [service, setService] = useState('')
  const [environment, setEnvironment] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const [instructions, setInstructions] = useState<SetupInstructions | null>(null)
  const [secret, setSecret] = useState<string | null>(null)
  const [keyPrefix, setKeyPrefix] = useState<string | null>(null)
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    getSetupTargets(controller.signal)
      .then((response) => setTargets(response.targets))
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : t('setup.error.targets'))
      })
    return () => controller.abort()
  }, [])

  const groups = useMemo(
    () => ({
      platform: targets.filter((target) => target.kind === 'platform'),
      language: targets.filter((target) => target.kind === 'language'),
    }),
    [targets],
  )

  // The status panel runs only once there is something to watch, and stops
  // once the service is connected: a poll that keeps going after the answer is
  // known is a request per two seconds for as long as the tab is open.
  useEffect(() => {
    if (!service || !instructions) return
    if (status?.state === 'connected') return

    let cancelled = false
    const ask = async () => {
      try {
        const next = await getSetupStatus({
          service,
          env: environment || undefined,
          key_prefix: keyPrefix ?? undefined,
        })
        if (!cancelled) setStatus(next)
      } catch {
        // A failing status poll is not worth an error banner over the
        // instructions the reader is in the middle of following.
      }
    }
    void ask()
    const timer = window.setInterval(() => void ask(), POLL_MS)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [service, environment, instructions, keyPrefix, status?.state])

  const render = useCallback(
    async (target: string) => {
      setSelected(target)
      setBusy(true)
      try {
        const rendered = await getSetupSnippet({
          target,
          service,
          environment: environment || undefined,
          api_key: secret ?? undefined,
        })
        setInstructions(rendered)
        setError(null)
      } catch (failure) {
        setError(failure instanceof ApiError ? failure.message : t('setup.error.render'))
      } finally {
        setBusy(false)
      }
    },
    [service, environment, secret],
  )

  // Clears everything the last service left behind, including the key: a
  // second service reusing the first one's key would report under the first
  // one's name, which is the single most common way quick setup goes wrong.
  function connectAnother() {
    setService('')
    setEnvironment('')
    setSelected(null)
    setInstructions(null)
    setSecret(null)
    setKeyPrefix(null)
    setStatus(null)
    setError(null)
  }

  async function onStart(event: FormEvent) {
    event.preventDefault()
    if (!service) return
    setBusy(true)
    try {
      if (mayMint) {
        const minted = await mintSetupKey({
          service,
          environment: environment || undefined,
          target: selected ?? undefined,
        })
        setSecret(minted.key_shown_once)
        setKeyPrefix(minted.key_prefix)
        if (minted.instructions) setInstructions(minted.instructions)
      }
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('setup.error.key'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="setup">
      <header className="setup-head">
        <h1>{t('setup.title')}</h1>
        <p className="setup-lede">{t('setup.lede')}</p>
      </header>

      {error && (
        <p className="setup-error" role="alert">
          {error}
        </p>
      )}

      <div className="setup-step">
        <h2>{t('setup.step1')}</h2>
        <form className="setup-form" onSubmit={onStart}>
          <input
            type="text"
            required
            placeholder={t('setup.serviceName.placeholder')}
            aria-label={t('setup.serviceName')}
            value={service}
            onChange={(event) => setService(event.target.value)}
          />
          <input
            type="text"
            placeholder={t('setup.environment.placeholder')}
            aria-label={t('setup.environment')}
            value={environment}
            onChange={(event) => setEnvironment(event.target.value)}
          />
          <button className="button button-primary" type="submit" disabled={busy || !service}>
            {mayMint
              ? busy
                ? t('setup.working')
                : t('setup.createKey')
              : t('setup.useService')}
          </button>
        </form>
        {!mayMint && (
          <p className="setup-lede">{t('setup.noMint')}</p>
        )}
      </div>

      {secret && (
        <div className="admin-secret">
          <strong>{t('setup.copyKey')}</strong>
          <code>{secret}</code>
          <button
            type="button"
            className="button"
            onClick={() => void navigator.clipboard?.writeText(secret)}
          >
            {t('invitations.copy')}
          </button>
        </div>
      )}

      <div className="setup-step">
        <h2>{t('setup.step2')}</h2>
        <p className="setup-group-title">{t('setup.noCodeChange')}</p>
        <div className="setup-targets">
          {groups.platform.map((target) => (
            <TargetCard
              key={target.id}
              target={target}
              active={selected === target.id}
              onSelect={() => void render(target.id)}
            />
          ))}
        </div>
        <p className="setup-group-title">{t('setup.inTheApp')}</p>
        <div className="setup-targets">
          {groups.language.map((target) => (
            <TargetCard
              key={target.id}
              target={target}
              active={selected === target.id}
              onSelect={() => void render(target.id)}
            />
          ))}
        </div>
      </div>

      {instructions && (
        <div className="setup-step">
          <h2>{t('setup.step3')}</h2>
          {instructions.snippets.map((snippet) => (
            <div className="setup-snippet" key={snippet.title}>
              <div className="setup-snippet-head">
                <span>
                  {snippet.title}
                  {snippet.filename ? ` · ${snippet.filename}` : ''}
                </span>
                <button
                  type="button"
                  className="button"
                  onClick={() => void navigator.clipboard?.writeText(snippet.body)}
                >
                  {t('invitations.copy')}
                </button>
              </div>
              <pre>
                <code>{snippet.body}</code>
              </pre>
            </div>
          ))}
          {instructions.notes && instructions.notes.length > 0 && (
            <ul className="setup-notes">
              {instructions.notes.map((note) => (
                <li key={note}>{note}</li>
              ))}
            </ul>
          )}
          {instructions.target.docs_url && (
            <p className="setup-lede">
              <a href={instructions.target.docs_url} target="_blank" rel="noreferrer">
                {t('setup.docsFor', { target: instructions.target.label })}
              </a>
            </p>
          )}
        </div>
      )}

      {instructions && status && (
        <div className="setup-step">
          <h2>{t('setup.step4')}</h2>
          <div className="setup-status" style={{ '--tone': TONE[status.state] } as CSSProperties} role="status">
            <p className="setup-status-headline">{status.headline}</p>
            {status.hint && <p className="setup-status-hint">{status.hint}</p>}
            {status.detail && <p className="setup-status-detail">{status.detail}</p>}
            {status.other_services && status.other_services.length > 0 && (
              <p className="setup-status-hint">
                {t('setup.arrivingAs', { names: status.other_services.join(', ') })}
              </p>
            )}
          </div>

          {/* Connecting used to end here, with a green panel and nothing to do
              next. The three things somebody actually does after their first
              service are: look at it, describe it so an alert can name an
              owner, and connect the second one — which is the same form,
              emptied, rather than a page reload. */}
          {status.state === 'connected' && (
            <ul className="setup-next">
              <li>
                <Link to={`/services/${encodeURIComponent(status.service)}`}>
                  {t('setup.open', { service: status.service })}
                </Link>
              </li>
              <li>
                <Link to="/admin/registry">{t('setup.describe')}</Link>
              </li>
              <li>
                <button type="button" className="button" onClick={connectAnother}>
                  {t('setup.another')}
                </button>
              </li>
            </ul>
          )}
        </div>
      )}

      {secret && mayMint && (
        <p className="setup-lede">
          <Link to="/admin/keys">{t('setup.keysLive')}</Link>
        </p>
      )}
    </section>
  )
}

function TargetCard({
  target,
  active,
  onSelect,
}: {
  target: SetupTarget
  active: boolean
  onSelect: () => void
}) {
  const t = useT()
  return (
    <button
      type="button"
      className={active ? 'setup-target setup-target-active' : 'setup-target'}
      onClick={onSelect}
      aria-pressed={active}
    >
      <span className="setup-target-label">{target.label}</span>
      <p className="setup-target-summary">{target.summary}</p>
      {target.auto_instrumented && <span className="setup-target-badge">{t('setup.noCodeBadge')}</span>}
    </button>
  )
}
