import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { useT } from '../i18n/I18nProvider'
import { ApiError, disableTOTP, enableTOTP, getTOTP, setupTOTP } from '../lib/api'
import type { TOTPStatus } from '../lib/api'
import { CopyButton } from '../ui/CopyButton'
import { useToast } from '../ui/Toast'

/*
 * Two-step sign-in on the account page.
 *
 * Off → "Turn on" asks the server for a secret and shows it as an otpauth
 * link and as text to type into the app (there is no QR library here, and a
 * phone pasting the link or a person typing 32 letters both work). The code
 * the app then shows is typed back to prove the scan worked; only then does
 * sign-in change, and the ten recovery codes are shown once.
 *
 * On → turning it off needs the password, so a session left open on
 * somebody's desk is not enough to remove the second step.
 */

type Stage = { kind: 'idle' } | { kind: 'setup'; secret: string; uri: string } | { kind: 'codes'; codes: string[] }

export function TwoStep() {
  const t = useT()
  const toast = useToast()
  const [status, setStatus] = useState<TOTPStatus | null>(null)
  const [stage, setStage] = useState<Stage>({ kind: 'idle' })
  const [input, setInput] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    getTOTP(controller.signal)
      .then(setStatus)
      .catch(() => {
        if (!controller.signal.aborted) setStatus(null)
      })
    return () => controller.abort()
  }, [])

  async function run(action: () => Promise<void>) {
    setBusy(true)
    setError(null)
    try {
      await action()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('twoStep.error'))
    } finally {
      setBusy(false)
    }
  }

  const begin = () =>
    run(async () => {
      const { secret, uri } = await setupTOTP()
      setInput('')
      setStage({ kind: 'setup', secret, uri })
    })

  const confirm = (event: FormEvent) => {
    event.preventDefault()
    void run(async () => {
      const { recovery_codes } = await enableTOTP(input.trim())
      setInput('')
      setStatus({ enabled: true, recovery_left: recovery_codes.length })
      setStage({ kind: 'codes', codes: recovery_codes })
    })
  }

  const turnOff = (event: FormEvent) => {
    event.preventDefault()
    void run(async () => {
      await disableTOTP(input)
      setInput('')
      setStatus({ enabled: false, recovery_left: 0 })
      toast.ok(t('twoStep.off.done'))
    })
  }

  if (status === null) return null

  return (
    <section className="admin-panel two-step" aria-labelledby="two-step-title">
      <h2 id="two-step-title" className="account-page-heading">
        {t('twoStep.title')}{' '}
        <span className={`two-step-state two-step-state-${status.enabled ? 'on' : 'off'}`}>
          {status.enabled ? t('twoStep.on') : t('twoStep.offState')}
        </span>
      </h2>
      <p className="admin-note">{t('twoStep.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {stage.kind === 'codes' ? (
        <div className="admin-secret" role="status">
          <strong>{t('twoStep.codes.title')}</strong>
          <p className="admin-note">{t('twoStep.codes.note')}</p>
          <ol className="recovery-codes">
            {stage.codes.map((code) => (
              <li key={code}>
                <code>{code}</code>
              </li>
            ))}
          </ol>
          <div className="config-actions">
            <CopyButton text={stage.codes.join('\n')} />
            <button type="button" className="button" onClick={() => setStage({ kind: 'idle' })}>
              {t('twoStep.codes.stored')}
            </button>
          </div>
        </div>
      ) : stage.kind === 'setup' ? (
        <form className="admin-form two-step-setup" onSubmit={confirm}>
          <ol className="two-step-steps">
            <li>
              {t('twoStep.setup.scan')}{' '}
              <a href={stage.uri}>{t('twoStep.setup.link')}</a>
            </li>
            <li>
              {t('twoStep.setup.type')} <code className="two-step-secret">{stage.secret.replace(/(.{4})/g, '$1 ').trim()}</code>{' '}
              <CopyButton text={stage.secret} />
            </li>
            <li>{t('twoStep.setup.confirm')}</li>
          </ol>
          <label className="field field-stacked">
            <span className="field-label">{t('twoStep.code')}</span>
            <input
              required
              autoComplete="one-time-code"
              inputMode="numeric"
              pattern="[0-9 ]{6,7}"
              value={input}
              onChange={(event) => setInput(event.target.value)}
            />
          </label>
          <div className="config-actions">
            <button type="button" className="button" onClick={() => setStage({ kind: 'idle' })}>
              {t('common.cancel')}
            </button>
            <button className="button button-primary" type="submit" disabled={busy}>
              {t('twoStep.setup.done')}
            </button>
          </div>
        </form>
      ) : status.enabled ? (
        <>
          <p className="admin-note">{t('twoStep.recoveryLeft', { count: status.recovery_left })}</p>
          <form className="admin-form password-form" onSubmit={turnOff}>
            <label className="field field-stacked">
              <span className="field-label">{t('accountPage.password.current')}</span>
              <input type="password" required autoComplete="current-password" value={input} onChange={(event) => setInput(event.target.value)} />
            </label>
            <button className="button button-danger" type="submit" disabled={busy}>
              {t('twoStep.off')}
            </button>
          </form>
        </>
      ) : (
        <button type="button" className="button button-primary" disabled={busy} onClick={() => void begin()}>
          {t('twoStep.turnOn')}
        </button>
      )}
    </section>
  )
}
