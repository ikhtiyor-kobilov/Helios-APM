import { useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createTransactionRule, deleteTransactionRule } from '../lib/api'
import type { TransactionRule } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { SelectField } from '../ui/Field'
import { Panel } from '../ui/primitives'
import { useToast } from '../ui/Toast'

/*
 * Transaction detection: what the list leaves out.
 *
 * The SDK names the spans, so a name cannot be changed here — but which names
 * are business transactions can. A health check polled every fifteen seconds
 * is the busiest transaction an application has and never what a customer
 * did. Excluding it takes it out of this list, the application's list and
 * every health rule over transactions; its spans are still stored and its own
 * page still answers.
 *
 * Collapsed by default: the list is what the page is opened for, and the rules
 * are visited once in a while.
 */
export function ExcludedTransactions({
  rules,
  services,
  mayEdit,
  onChange,
}: {
  rules: TransactionRule[]
  services: string[]
  mayEdit: boolean
  onChange: () => void
}) {
  const t = useT()
  const toast = useToast()
  const [service, setService] = useState('')
  const [pattern, setPattern] = useState('')
  const [busy, setBusy] = useState(false)

  async function add(event: FormEvent) {
    event.preventDefault()
    if (!pattern.trim()) return
    setBusy(true)
    try {
      await createTransactionRule({ service, pattern: pattern.trim() })
      setPattern('')
      onChange()
      toast.ok(t('txrules.added', { pattern: pattern.trim() }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('txrules.error'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(rule: TransactionRule) {
    try {
      await deleteTransactionRule(rule.id)
      onChange()
      toast.ok(t('txrules.removed', { pattern: rule.pattern }), {
        label: t('common.undo'),
        run: () =>
          void createTransactionRule({ service: rule.service, pattern: rule.pattern, ...(rule.note ? { note: rule.note } : {}) }).then(onChange, () =>
            toast.error(t('txrules.error')),
          ),
      })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('txrules.error'))
    }
  }

  return (
    <Panel className="tx-rules">
      <details>
        <summary>
          {t('txrules.title')} <span className="num">{rules.length}</span>
        </summary>
        <p className="tx-rules-hint">{t('txrules.hint')}</p>

        {rules.length > 0 && (
          <ul className="tx-rules-list">
            {rules.map((rule) => (
              <li key={rule.id}>
                <code>{rule.pattern}</code>
                <span className="cell-sub">{rule.service || t('txrules.everyService')}</span>
                {rule.note && <span className="cell-sub">{rule.note}</span>}
                {mayEdit && (
                  <button
                    type="button"
                    className="button"
                    onClick={() => void remove(rule)}
                    aria-label={t('txrules.remove.label', { pattern: rule.pattern })}
                  >
                    {t('txrules.remove')}
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}

        {mayEdit && (
          <form data-guard className="tx-rules-form" onSubmit={(event) => void add(event)}>
            <input
              type="text"
              required
              maxLength={512}
              value={pattern}
              placeholder={t('txrules.pattern.placeholder')}
              aria-label={t('txrules.pattern')}
              onChange={(event) => setPattern(event.target.value)}
            />
            <SelectField
              label={t('common.service')}
              value={service}
              onChange={setService}
              options={[
                { value: '', label: t('txrules.everyService') },
                ...services.map((name) => ({ value: name, label: name })),
              ]}
            />
            <button type="submit" className="button" disabled={busy || !pattern.trim()}>
              {t('txrules.add')}
            </button>
          </form>
        )}
      </details>
    </Panel>
  )
}
