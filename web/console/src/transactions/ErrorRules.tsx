import { useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createErrorRule, deleteErrorRule } from '../lib/api'
import type { ErrorRule, ErrorRuleKind } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { SelectField } from '../ui/Field'
import { Panel } from '../ui/primitives'
import { useToast } from '../ui/Toast'

/*
 * Error detection: the failures that are not errors.
 *
 * The SDK sets a span's status by convention, not by what the application
 * meant: an HTTP client marks every 404 it receives as an error, so a service
 * that looks a customer up and finds no one is red on the map and burns its
 * objective for doing its job. A rule here names such a failure once — an
 * HTTP status or class, or an exception type — and the collector stores the
 * matching spans as not failed from then on.
 *
 * It sits beside the excluded transactions because it is the same kind of
 * decision — how the estate is judged, not what it sent — and like them it is
 * collapsed: it is visited once in a while, not read during an incident. The
 * hint says plainly that a rule works forward only, because a rule that does
 * not repaint the last hour looks broken to whoever just saved it.
 */
export function ErrorRules({
  rules,
  services,
  mayEdit,
  onChange,
}: {
  rules: ErrorRule[]
  services: string[]
  mayEdit: boolean
  onChange: () => void
}) {
  const t = useT()
  const toast = useToast()
  const [kind, setKind] = useState<ErrorRuleKind>('http_status')
  const [service, setService] = useState('')
  const [match, setMatch] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)

  // An exception rule with a message condition says both: the type, and the
  // text its root cause's message must hold.
  const describe = (rule: Pick<ErrorRule, 'kind' | 'match' | 'message'>) =>
    rule.kind === 'http_status'
      ? t('errrules.http', { match: rule.match })
      : rule.message
        ? t('errrules.withMessage', { match: rule.match, message: rule.message })
        : rule.match

  async function add(event: FormEvent) {
    event.preventDefault()
    const value = match.trim()
    if (!value) return
    setBusy(true)
    try {
      const text = kind === 'exception' ? message.trim() : ''
      await createErrorRule({ service, kind, match: value, ...(text ? { message: text } : {}) })
      setMatch('')
      setMessage('')
      onChange()
      toast.ok(t('errrules.added', { match: describe({ kind, match: value, message: text }) }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('errrules.error'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(rule: ErrorRule) {
    try {
      await deleteErrorRule(rule.id)
      onChange()
      // Undone from the toast rather than asked first: the rule is a few
      // fields, and putting them back is the whole of the undo.
      const again = { service: rule.service, kind: rule.kind, match: rule.match, ...(rule.message ? { message: rule.message } : {}), ...(rule.note ? { note: rule.note } : {}) }
      toast.ok(t('errrules.removed', { match: describe(rule) }), {
        label: t('common.undo'),
        run: () => void createErrorRule(again).then(onChange, () => toast.error(t('errrules.error'))),
      })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('errrules.error'))
    }
  }

  return (
    <Panel className="tx-rules">
      <details>
        <summary>
          {t('errrules.title')} <span className="num">{rules.length}</span>
        </summary>
        <p className="tx-rules-hint">{t('errrules.hint')}</p>

        {rules.length > 0 && (
          <ul className="tx-rules-list">
            {rules.map((rule) => (
              <li key={rule.id}>
                <code>{describe(rule)}</code>
                <span className="cell-sub">{rule.service || t('txrules.everyService')}</span>
                {rule.note && <span className="cell-sub">{rule.note}</span>}
                {mayEdit && (
                  <button
                    type="button"
                    className="button"
                    onClick={() => void remove(rule)}
                    aria-label={t('errrules.remove.label', { match: describe(rule) })}
                  >
                    {t('errrules.remove')}
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}

        {mayEdit && (
          <form data-guard className="tx-rules-form" onSubmit={(event) => void add(event)}>
            <SelectField
              label={t('errrules.kind')}
              value={kind}
              onChange={(value) => setKind(value as ErrorRuleKind)}
              options={[
                { value: 'http_status', label: t('errrules.kind.http_status') },
                { value: 'exception', label: t('errrules.kind.exception') },
              ]}
            />
            <input
              type="text"
              required
              maxLength={256}
              value={match}
              placeholder={t(`errrules.match.${kind}.placeholder`)}
              aria-label={t(`errrules.match.${kind}`)}
              onChange={(event) => setMatch(event.target.value)}
            />
            {kind === 'exception' && (
              <input
                type="text"
                maxLength={256}
                value={message}
                placeholder={t('errrules.message.placeholder')}
                aria-label={t('errrules.message')}
                onChange={(event) => setMessage(event.target.value)}
              />
            )}
            <SelectField
              label={t('common.service')}
              value={service}
              onChange={setService}
              options={[
                { value: '', label: t('txrules.everyService') },
                ...services.map((name) => ({ value: name, label: name })),
              ]}
            />
            <button type="submit" className="button" disabled={busy || !match.trim()}>
              {t('errrules.add')}
            </button>
          </form>
        )}
      </details>
    </Panel>
  )
}
