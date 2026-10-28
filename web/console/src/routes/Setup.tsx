import { useEffect, useMemo, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import { Link } from 'react-router'

import { ApiError, getSetupSnippet, getSetupStatus, getSetupTargets, mintSetupKey } from '../lib/api'
import type { SetupInstructions, SetupState, SetupStatus, SetupTarget } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { Highlighted } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'
import './setup.css'
import { useT } from '../i18n/I18nProvider'

/*
 * Quick setup: type a name, pick how the service runs, paste one block, watch
 * it connect.
 *
 * It used to be four steps with a "Create ingest key" button between the name
 * and the runtime, twelve cards with a paragraph each, and a copy button per
 * snippet. The button was the step people missed — they picked a runtime
 * first and got a snippet without a key in it. Now picking the runtime *is*
 * the commit: the key is minted then, once per service name, and reused if
 * the reader switches runtimes, so trying Docker and then Node does not leave
 * two keys behind.
 *
 * The status panel is still the point. "Waiting for data" is true of success
 * and of every failure, so the server distinguishes the usual causes from what
 * the collector actually recorded, and the rail at the top shows the answer.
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

/** The minted key belongs to the name it was minted for. Remembered together
 *  so a renamed service never reuses the previous name's key — a key reused
 *  across services reports under the first one's name, the single most common
 *  way quick setup went wrong. */
interface Minted {
  service: string
  secret: string
  prefix: string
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
  const [minted, setMinted] = useState<Minted | null>(null)
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const nameRef = useRef<HTMLInputElement>(null)

  const name = service.trim()
  const key = minted && minted.service === name ? minted : null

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

  // Platforms first (no code change), then languages: the server's order,
  // kept, but in one row of chips rather than two headed grids.
  const ordered = useMemo(
    () => [...targets].sort((a, b) => (a.kind === b.kind ? 0 : a.kind === 'platform' ? -1 : 1)),
    [targets],
  )

  // Instructions rendered for another name are stale the moment the name
  // changes: they carry the old OTEL_SERVICE_NAME and possibly the old key.
  useEffect(() => {
    if (instructions && minted && minted.service !== name) {
      setInstructions(null)
      setSelected(null)
      setStatus(null)
    }
  }, [name])

  // The status panel runs only once there is something to watch, and stops
  // once the service is connected: a poll that keeps going after the answer is
  // known is a request per two seconds for as long as the tab is open.
  useEffect(() => {
    if (!name || !instructions) return
    if (status?.state === 'connected') return

    let cancelled = false
    const ask = async () => {
      try {
        const next = await getSetupStatus({
          service: name,
          env: environment || undefined,
          key_prefix: key?.prefix,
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
  }, [name, environment, instructions, key?.prefix, status?.state])

  async function pick(target: string) {
    if (!name) {
      nameRef.current?.focus()
      return
    }
    setSelected(target)
    setBusy(true)
    try {
      if (mayMint && !key) {
        const fresh = await mintSetupKey({ service: name, environment: environment || undefined, target })
        setMinted({ service: name, secret: fresh.key_shown_once, prefix: fresh.key_prefix })
        setInstructions(
          fresh.instructions ??
            (await getSetupSnippet({
              target,
              service: name,
              environment: environment || undefined,
              api_key: fresh.key_shown_once,
            })),
        )
      } else {
        setInstructions(
          await getSetupSnippet({
            target,
            service: name,
            environment: environment || undefined,
            api_key: key?.secret,
          }),
        )
      }
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('setup.error.render'))
    } finally {
      setBusy(false)
    }
  }

  // Clears everything the last service left behind, including the key.
  function connectAnother() {
    setService('')
    setEnvironment('')
    setSelected(null)
    setInstructions(null)
    setMinted(null)
    setStatus(null)
    setError(null)
    nameRef.current?.focus()
  }

  const connected = status?.state === 'connected'
  const rail = [
    { key: 'name', done: !!name },
    { key: 'runtime', done: !!instructions },
    { key: 'run', done: !!status && status.state !== 'waiting' },
    { key: 'data', done: connected },
  ]
  const current = rail.findIndex((step) => !step.done)

  // One "copy all" only when every block is a shell command: concatenating a
  // compose file and an env file into one paste would be wrong for both.
  const allShell = instructions?.snippets.every((snippet) => !snippet.filename) ?? false
  const chosen = ordered.find((target) => target.id === selected) ?? null

  return (
    <section className="setup">
      <header className="setup-head">
        <h1>{t('setup.title')}</h1>
        <p className="setup-lede">{t('setup.lede')}</p>
      </header>

      <ol className="setup-rail" aria-label={t('setup.progress')}>
        {rail.map((step, index) => (
          <li
            key={step.key}
            data-state={step.done ? 'done' : index === current ? 'current' : 'todo'}
            aria-current={index === current ? 'step' : undefined}
          >
            <span className="setup-rail-dot" aria-hidden="true">
              {step.done ? '✓' : index + 1}
            </span>
            {t(`setup.rail.${step.key}`)}
          </li>
        ))}
      </ol>

      {error && (
        <p className="setup-error" role="alert">
          {error}
        </p>
      )}

      <div className="setup-card">
        <div className="setup-form">
          <label className="setup-field">
            <span>{t('setup.serviceName')}</span>
            <input
              ref={nameRef}
              type="text"
              autoFocus
              placeholder={t('setup.serviceName.placeholder')}
              value={service}
              onChange={(event) => setService(event.target.value)}
            />
          </label>
          <label className="setup-field setup-field-small">
            <span>{t('setup.environment')}</span>
            <input
              type="text"
              placeholder={t('setup.environment.placeholder')}
              value={environment}
              onChange={(event) => setEnvironment(event.target.value)}
            />
          </label>
        </div>

        <div className="setup-runtime">
          <p className="setup-group-title">{name ? t('setup.pickRuntime') : t('setup.nameFirst')}</p>
          <div className="setup-chips" role="group" aria-label={t('setup.pickRuntime')}>
            {ordered.map((target) => (
              <button
                key={target.id}
                type="button"
                className="setup-chip"
                aria-pressed={selected === target.id}
                disabled={busy || !name}
                title={target.summary}
                onClick={() => void pick(target.id)}
              >
                {target.label}
                {target.auto_instrumented && (
                  <span className="setup-chip-badge" title={t('setup.noCodeBadge')}>
                    {t('setup.auto')}
                  </span>
                )}
              </button>
            ))}
          </div>
          {chosen && <p className="setup-lede setup-chosen">{chosen.summary}</p>}
          {!mayMint && <p className="setup-lede">{t('setup.noMint')}</p>}
        </div>
      </div>

      {instructions && (
        <div className="setup-card setup-reveal">
          <div className="setup-card-head">
            <h2>{t('setup.copyRun')}</h2>
            {allShell && instructions.snippets.length > 1 && (
              <CopyButton
                className="button-primary"
                label={t('setup.copyAll')}
                text={instructions.snippets.map((snippet) => snippet.body).join('\n\n')}
              />
            )}
          </div>

          {key && (
            // The key is already inside the snippets; it is shown on its own
            // too, once, for whoever keeps keys in a secret store instead.
            <p className="setup-key">
              <span>{t('setup.keyInside')}</span>
              <code>{key.secret}</code>
              <CopyButton text={key.secret} />
            </p>
          )}

          {instructions.snippets.map((snippet, index) => (
            <div className="setup-snippet" key={snippet.title}>
              <div className="setup-snippet-head">
                <span>
                  <b>{index + 1}</b> {snippet.title}
                  {snippet.filename ? ` · ${snippet.filename}` : ''}
                </span>
                <CopyButton text={snippet.body} />
              </div>
              <pre>
                <code>
                  <Highlighted text={snippet.body} lang={snippet.language === 'bash' ? 'shell' : undefined} />
                </code>
              </pre>
            </div>
          ))}

          {((instructions.notes && instructions.notes.length > 0) || instructions.target.docs_url) && (
            <details className="setup-more">
              <summary>{t('setup.more')}</summary>
              {instructions.notes && (
                <ul className="setup-notes">
                  {instructions.notes.map((note) => (
                    <li key={note}>{note}</li>
                  ))}
                </ul>
              )}
              {instructions.target.docs_url && (
                <a href={instructions.target.docs_url} target="_blank" rel="noreferrer">
                  {t('setup.docsFor', { target: instructions.target.label })}
                </a>
              )}
            </details>
          )}
        </div>
      )}

      {instructions && status && (
        <div
          className="setup-status setup-reveal"
          data-state={status.state}
          style={{ '--tone': TONE[status.state] } as CSSProperties}
          role="status"
        >
          <p className="setup-status-headline">
            <span className="setup-status-dot" aria-hidden="true" />
            {status.headline}
          </p>
          {status.hint && <p className="setup-status-hint">{status.hint}</p>}
          {status.detail && <p className="setup-status-detail">{status.detail}</p>}
          {status.other_services && status.other_services.length > 0 && (
            <p className="setup-status-hint">{t('setup.arrivingAs', { names: status.other_services.join(', ') })}</p>
          )}

          {/* The three things somebody does after their first service: look
              at it, describe it so an alert can name an owner, and connect
              the second one — the same form, emptied. */}
          {connected && (
            <ul className="setup-next">
              <li>
                <Link className="button button-primary" to={`/services/${encodeURIComponent(status.service)}`}>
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

      {key && (
        <p className="setup-lede">
          <Link to="/admin/keys">{t('setup.keysLive')}</Link>
        </p>
      )}
    </section>
  )
}
