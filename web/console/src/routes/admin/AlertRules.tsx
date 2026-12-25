import { cloneElement, useCallback, useEffect, useId, useState } from 'react'
import type { FormEvent, ReactElement } from 'react'

import { RequirePermission } from '../../auth/guards'
import {
  ApiError,
  LOG_LEVELS,
  createAlertRule,
  deleteAlertRule,
  getAlertRules,
  getChannels,
  getRED,
  getLogVolume,
  getSyntheticResults,
  getSyntheticChecks,
  updateAlertRule,
} from '../../lib/api'
import type {
  AlertMetric,
  AlertRule,
  AlertRuleInput,
  HealthScope,
  NotificationChannel,
  RuleKind,
  Severity,
  SyntheticCheck,
} from '../../lib/api'
import { HealthCriteriaEditor, describeCriteria, formatAmount } from './HealthCriteria'
import { describePreview, previewLogRule, previewRule, previewSyntheticRule } from './rulePreview'
import { fillLogVolume } from '../../charts/buckets'
import type { RulePreview } from './rulePreview'
import { NameSearch, useFilteredPage } from '../../ui/NameSearch'
import { useSort } from '../../ui/useSort'
import { Pager } from '../../ui/Pager'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { SelectField } from '../../ui/Field'
import { severityLabel } from '../../lib/severity'
import { ruleTitle } from '../../lib/ruleTitle'
import { formatSpan } from '../../lib/format'

/*
 * Alert rules.
 *
 * The form asks for the four things a rule cannot be written without — what to
 * watch, when it counts as broken, how long it has to stay broken, and who
 * hears about it — and nothing else. Everything the evaluator supports beyond
 * that has a default that is right most of the time.
 *
 */

/* Values only. The label and its hint are looked up at render, because a
   module constant is built before a locale has been resolved. */
/** The most runs the results endpoint returns. */
const SYNTHETIC_RUNS = 1000

const KINDS: RuleKind[] = ['health', 'threshold', 'baseline_deviation', 'heartbeat', 'log_match', 'synthetic']

/** What a new health rule starts as: every tier, critical past 10% errors,
 *  warning past 2% or a p95 three times the hour before. The two most common
 *  health rules anybody writes, in one. */
function healthDefaults(): AlertRuleInput['definition'] {
  return {
    scope: 'service',
    min_calls: 10,
    critical: { match: 'any', conditions: [{ metric: 'error_rate', comparator: '>', threshold: 0.1 }] },
    warning: {
      match: 'any',
      conditions: [
        { metric: 'error_rate', comparator: '>', threshold: 0.02 },
        { metric: 'latency_p95', comparator: '>', threshold: 3, relative: true },
      ],
    },
  }
}

const METRICS: AlertMetric[] = ['latency_p99', 'latency_p50', 'error_rate', 'rate']

/*
 * Thresholds are stored in the units the evaluator compares in — nanoseconds
 * for a latency, a 0..1 fraction for an error rate — and typed in the units a
 * person thinks in. Asking for nanoseconds in a form is how somebody writes a
 * rule that fires on every request forever.
 */
const UNIT: Record<AlertMetric, { label: string; toStored: (shown: number) => number; toShown: (stored: number) => number }> = {
  latency_p99: { label: 'ms', toStored: (shown) => shown * 1e6, toShown: (stored) => stored / 1e6 },
  latency_p50: { label: 'ms', toStored: (shown) => shown * 1e6, toShown: (stored) => stored / 1e6 },
  error_rate: { label: '%', toStored: (shown) => shown / 100, toShown: (stored) => stored * 100 },
  rate: { label: '/s', toStored: (shown) => shown, toShown: (stored) => stored },
}
const SEVERITIES: Severity[] = ['critical', 'warning', 'info']

/** The shape a new rule starts in: a p99 threshold on production, which is the
 *  rule almost everybody writes first. */
function blankRule(): AlertRuleInput {
  return {
    name: '',
    kind: 'threshold',
    service: '',
    environment: 'production',
    severity: 'warning',
    enabled: true,
    for_seconds: 300,
    escalate_after_seconds: 900,
    // A flap inside five minutes is the same alert, not a recovery and a new page.
    resolve_after_seconds: 300,
    repeat_every_seconds: 0,
    // One second, in the nanoseconds the evaluator compares against.
    definition: { metric: 'latency_p99', comparator: '>', threshold: 1e9, sigma: 3, stale_after_seconds: 300 },
    channel_ids: [],
    escalation_channel_ids: [],
  }
}

/** A rule as the API takes it back: the id is in the path, and the origin is
 *  read-only, so the API refuses either in the body. */
function ruleInput(rule: AlertRule): AlertRuleInput {
  const { id: _id, origin: _origin, ...input } = rule
  return input
}

export function AlertRules() {
  const t = useT()
  const [rules, setRules] = useState<AlertRule[]>([])
  // Automatic rules are written per service, so this list grows with the
  // estate whether or not anybody writes one.
  const { sorted: sortedRules, header: ruleHeader } = useSort(rules, {
    name: { compare: (a, b) => ruleTitle(t, a.name).localeCompare(ruleTitle(t, b.name)) },
    kind: { compare: (a, b) => a.kind.localeCompare(b.kind) },
    target: { compare: (a, b) => (a.service ?? '').localeCompare(b.service ?? '') },
    for: { compare: (a, b) => a.for_seconds - b.for_seconds, numeric: true },
  })
  const { filtered: filteredRules, shown: shownRules, page: rulePage } = useFilteredPage(
    sortedRules,
    (rule) => [rule.name, ruleTitle(t, rule.name), rule.service, rule.operation, rule.kind],
    25,
  )
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState<AlertRuleInput>(blankRule)
  const [editing, setEditing] = useState<number | null>(null)
  const [previews, setPreviews] = useState<Record<number, RulePreview | 'loading'>>({})
  const [checks, setChecks] = useState<SyntheticCheck[]>([])

  const [loaded, setLoaded] = useState(false)
  const confirm = useConfirm()
  const toast = useToast()
  const load = useCallback(async () => {
    try {
      const [ruleResponse, channelResponse, checkResponse] = await Promise.all([
        getAlertRules(),
        getChannels(),
        // The same for a synthetic rule and its check.
        getSyntheticChecks().catch(() => ({ checks: [] })),
      ])
      setRules(ruleResponse.rules ?? [])
      setChecks(checkResponse.checks ?? [])
      setChannels(channelResponse.channels ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('rules.error.read'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      if (editing === null) await createAlertRule(draft)
      else await updateAlertRule(editing, draft)
      toast.ok(t('rules.saved', { rule: draft.name }))
      setDraft(blankRule())
      setEditing(null)
      setError(null)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('rules.error.save'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(rule: AlertRule) {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: rule.name }),
      body: t('rules.delete.body'),
      confirmLabel: t('admin.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteAlertRule(rule.id)
      if (editing === rule.id) {
        setEditing(null)
        setDraft(blankRule())
      }
      await load()
      toast.ok(t('rules.deleted', { rule: rule.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rules.error.delete'))
    }
  }

  /** Editing loads the rule into the same form that creates one: two forms for
   *  one object is two places to fix the next time a field is added. */
  function edit(rule: AlertRule) {
    setDraft(ruleInput(rule))
    setEditing(rule.id)
  }

  async function toggle(rule: AlertRule) {
    try {
      await updateAlertRule(rule.id, { ...ruleInput(rule), enabled: !rule.enabled })
      await load()
      toast.ok(t(rule.enabled ? 'rules.disabled' : 'rules.enabled', { rule: rule.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('rules.error.change'))
    }
  }

  /*
   * A rule nobody can test is a rule that gets silenced permanently the first
   * night it pages six times. Preview replays the last day of the same series
   * the evaluator reads and says how often this rule would have fired on it.
   * It is per row and on demand: replaying every rule on load would be one
   * ClickHouse query per rule for an answer nobody asked for.
   */
  async function preview(rule: AlertRule, days = 1) {
    setPreviews((current) => ({ ...current, [rule.id]: 'loading' }))
    const to = new Date()
    const from = new Date(to.getTime() - days * 24 * 60 * 60 * 1000)
    try {
      if (rule.kind === 'synthetic' && rule.definition.check_id) {
        // The check's own recorded runs. The API stops at SYNTHETIC_RUNS; a check
        // that ran more often than that in a day is replayed from its oldest run
        // returned, and the preview says from when.
        const { results } = await getSyntheticResults(rule.definition.check_id, SYNTHETIC_RUNS)
        const runs = results ?? []
        const result = previewSyntheticRule(rule, runs, from, runs.length >= SYNTHETIC_RUNS)
        setPreviews((current) => ({ ...current, [rule.id]: result }))
        setError(null)
        return
      }
      if (rule.kind === 'log_match') {
        // The same filter the evaluator counts with: the rule's search, its
        // lowest level and its attributes, in five-minute buckets.
        const d = rule.definition
        const volume = await getLogVolume({
          from: from.toISOString(),
          to: to.toISOString(),
          service: rule.service,
          ...(rule.environment ? { env: rule.environment } : {}),
          ...(d.search ? { q: d.search } : {}),
          ...(d.level ? { level: d.level } : {}),
          attr: Object.entries(d.attributes ?? {}).map(([key, value]) => `${key}=${value}`),
          step: 300,
        })
        const result = { ...previewLogRule(rule, fillLogVolume(volume), volume.step_seconds || 300), days }
        setPreviews((current) => ({ ...current, [rule.id]: result }))
        setError(null)
        return
      }
      const series = await getRED({
        from: from.toISOString(),
        to: to.toISOString(),
        service: rule.service,
        ...(rule.environment ? { env: rule.environment } : {}),
        ...(rule.operation ? { operation: rule.operation } : {}),
        // A week at one-minute buckets is ten thousand points for one row; five
        // minutes is the evaluator's own window, so the answer stays the same.
        step: days > 1 ? '300s' : '60s',
      })
      const result = { ...previewRule(rule, series.points ?? [], series.step_seconds || 60), days }
      setPreviews((current) => ({ ...current, [rule.id]: result }))
      setError(null)
    } catch (failure) {
      setPreviews((current) => {
        const next = { ...current }
        delete next[rule.id]
        return next
      })
      setError(failure instanceof ApiError ? failure.message : t('rules.error.preview'))
    }
  }

  const unit = UNIT[draft.definition.metric ?? 'latency_p99']

  const setDefinition = (patch: Partial<AlertRuleInput['definition']>) =>
    setDraft((current) => ({ ...current, definition: { ...current.definition, ...patch } }))

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('rules.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <RequirePermission permission="alerts:write" fallback={<p className="admin-note">{t('admin.readOnly')}</p>}>
        <form data-guard className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
          {/* Three questions, in the order a rule is thought through: what is
              watched, when it fires, and how loud. A row of bare controls whose
              placeholders vanished once they held "300" and "900" said none of it. */}
          <fieldset className="admin-rule-group">
            <legend>{t('rules.group.target')}</legend>
            <Labelled label={t('rules.name')}>
              <input
                required
                placeholder={t('rules.name.placeholder')}
                value={draft.name}
                onChange={(event) => setDraft({ ...draft, name: event.target.value })}
              />
            </Labelled>
            {/* What each kind means is the option's second line rather than a
                clause bolted onto its name: a native <option> could carry only one
                string, so the two had to share one. */}
            <SelectField
              layout="stacked"
              label={t('rules.kind')}
              value={draft.kind}
              onChange={(value) =>
                setDraft({
                  ...draft,
                  kind: value as RuleKind,
                  // A health rule's definition is a different shape; starting it
                  // from the defaults beats an empty builder.
                  ...(value === 'health' && !draft.definition.scope ? { definition: healthDefaults() } : {}),
                  // A log rule's threshold is a count of lines; the default one is
                  // a latency in nanoseconds and would never fire.
                  ...(value === 'log_match' ? { definition: { comparator: '>', threshold: 0 } } : {}),
                  // Availability as a share; 99% is a sensible first floor.
                  ...(value === 'synthetic' ? { definition: { threshold: 0.99 } } : {}),
                })
              }
              wide
              options={KINDS.map((kind) => ({
                value: kind,
                label: t(`rules.kind.${kind}`),
                hint: t(`rules.kind.${kind}.hint`),
              }))}
            />
            {draft.kind === 'health' ? (
              <>
                <SelectField
                  layout="stacked"
                  label={t('rules.health.scope')}
                  value={draft.definition.scope ?? 'service'}
                  onChange={(value) => {
                    const scope = value as HealthScope
                    // The share metrics exist only on a transaction; leaving one
                    // behind on a tier scope is a rule the API refuses.
                    const strip = (criteria: typeof draft.definition.critical) =>
                      criteria && scope !== 'transaction'
                        ? {
                            ...criteria,
                            conditions: criteria.conditions.filter(
                              (condition) => condition.metric !== 'slow_share' && condition.metric !== 'stalled_share',
                            ),
                          }
                        : criteria
                    const definition = { ...draft.definition, scope }
                    const critical = strip(draft.definition.critical)
                    const warning = strip(draft.definition.warning)
                    if (critical) definition.critical = critical
                    if (warning) definition.warning = warning
                    setDraft({ ...draft, operation: scope === 'transaction' ? (draft.operation ?? '') : '', definition })
                  }}
                  wide
                  options={(['service', 'transaction', 'database'] as HealthScope[]).map((scope) => ({
                    value: scope,
                    label: t(`rules.health.scope.${scope}`),
                    hint: t(`rules.health.scope.${scope}.hint`),
                  }))}
                />
                <Labelled label={draft.definition.scope === 'database' ? t('rules.health.database') : t('common.service')}>
                  <input
                    placeholder={
                      draft.definition.scope === 'database'
                        ? t('rules.health.database.placeholder')
                        : t('rules.health.service.placeholder')
                    }
                    value={draft.service}
                    onChange={(event) => setDraft({ ...draft, service: event.target.value })}
                  />
                </Labelled>
                {draft.definition.scope === 'transaction' && (
                  <Labelled label={t('rules.health.operation')}>
                    <input
                      placeholder={t('rules.health.operation.placeholder')}
                      value={draft.operation ?? ''}
                      onChange={(event) => setDraft({ ...draft, operation: event.target.value })}
                    />
                  </Labelled>
                )}
                <Labelled label={t('admin.column.application')}>
                  <input
                    placeholder={t('rules.health.application.placeholder')}
                    value={draft.definition.application ?? ''}
                    onChange={(event) => setDefinition({ application: event.target.value })}
                  />
                </Labelled>
                <Labelled label={t('rules.field.environment')}>
                  <input
                    placeholder={t('rules.field.environment.placeholder')}
                    value={draft.environment}
                    onChange={(event) => setDraft({ ...draft, environment: event.target.value })}
                  />
                </Labelled>
              </>
            ) : (
              <>
                <Labelled label={t('common.service')}>
                  <input
                    required
                    placeholder={t('rules.field.service.placeholder')}
                    value={draft.service}
                    onChange={(event) => setDraft({ ...draft, service: event.target.value })}
                  />
                </Labelled>
                <Labelled label={t('rules.field.environment')}>
                  <input
                    placeholder={t('rules.field.environment.placeholder')}
                    value={draft.environment}
                    onChange={(event) => setDraft({ ...draft, environment: event.target.value })}
                  />
                </Labelled>
              </>
            )}

            {draft.kind === 'synthetic' && (
              <SelectField
                layout="stacked"
                label={t('rules.synthetic.check')}
                value={String(draft.definition.check_id ?? 0)}
                onChange={(value) => setDefinition({ check_id: Number(value) })}
                wide
                options={[
                  { value: '0', label: t('rules.synthetic.choose') },
                  ...checks.map((check) => ({ value: String(check.id), label: check.name, hint: check.url })),
                ]}
              />
            )}
          </fieldset>

          <fieldset className="admin-rule-group">
            <legend>{t('rules.group.condition')}</legend>
            {draft.kind === 'health' && (
              <>
                <Labelled label={t('rules.health.minCalls')}>
                  <input
                    type="number"
                    min="0"
                    placeholder={t('rules.health.minCalls')}
                    value={draft.definition.min_calls ?? 0}
                    onChange={(event) => setDefinition({ min_calls: Number(event.target.value) })}
                  />
                </Labelled>
                {(['critical', 'warning'] as const).map((level) => (
                  <HealthCriteriaEditor
                    key={level}
                    level={level}
                    scope={draft.definition.scope ?? 'service'}
                    value={draft.definition[level]}
                    onChange={(criteria) =>
                      setDraft((current) => {
                        const definition = { ...current.definition }
                        if (criteria) definition[level] = criteria
                        else delete definition[level]
                        return { ...current, definition }
                      })
                    }
                  />
                ))}
              </>
            )}
            {draft.kind === 'synthetic' && (
              <Labelled label={t('rules.synthetic.availability')}>
                <input
                  type="number"
                  min={0}
                  max={100}
                  step="any"
                  placeholder={t('rules.synthetic.availability')}
                  value={Math.round((draft.definition.threshold ?? 0) * 10000) / 100}
                  onChange={(event) => setDefinition({ threshold: Number(event.target.value) / 100 })}
                />
              </Labelled>
            )}

            {draft.kind === 'log_match' && (
              <>
                <Labelled label={t('rules.log.search')}>
                  <input
                    placeholder={t('rules.log.search.placeholder')}
                    value={draft.definition.search ?? ''}
                    onChange={(event) => setDefinition({ search: event.target.value })}
                  />
                </Labelled>
                <SelectField
                  layout="stacked"
                  label={t('rules.log.level')}
                  value={draft.definition.level ?? ''}
                  onChange={(value) => setDefinition({ level: value })}
                  options={[
                    { value: '', label: t('logs.level.any') },
                    ...LOG_LEVELS.map((name) => ({ value: name, label: t('logs.level.andAbove', { level: name }) })),
                  ]}
                />
                {/* Uncontrolled: rebuilding `key=value` from the parsed pair on
                    every keystroke would put the `=` in before it was typed. */}
                <Labelled label={t('rules.log.attribute')}>
                  <input
                    key={editing ?? 'new'}
                    placeholder="key=value"
                    defaultValue={Object.entries(draft.definition.attributes ?? {})
                      .map(([key, value]) => `${key}=${value}`)
                      .join('')}
                    onChange={(event) => {
                      const [key, ...rest] = event.target.value.split('=')
                      setDefinition({ attributes: key ? { [key]: rest.join('=') } : {} })
                    }}
                  />
                </Labelled>
                <SelectField
                  layout="stacked"
                  label={t('rules.comparator')}
                  value={draft.definition.comparator ?? '>'}
                  onChange={(value) => setDefinition({ comparator: value as '>' | '<' })}
                  options={[
                    { value: '>', label: t('rules.comparator.above') },
                    { value: '<', label: t('rules.comparator.below') },
                  ]}
                />
                <Labelled label={t('rules.log.count')}>
                  <input
                    type="number"
                    min={0}
                    placeholder={t('rules.log.count')}
                    value={draft.definition.threshold ?? 0}
                    onChange={(event) => setDefinition({ threshold: Number(event.target.value) })}
                  />
                </Labelled>
              </>
            )}

            {draft.kind !== 'heartbeat' &&
              draft.kind !== 'health' &&
              draft.kind !== 'log_match' &&
              draft.kind !== 'synthetic' && (
              <>
                <SelectField
                  layout="stacked"
                  label={t('rules.metric')}
                  value={draft.definition.metric ?? 'latency_p99'}
                  onChange={(value) => setDefinition({ metric: value as AlertMetric })}
                  options={METRICS.map((metric) => ({ value: metric, label: t(`alert.metric.${metric}`) }))}
                />
                {draft.kind === 'threshold' ? (
                  <>
                    <SelectField
                      layout="stacked"
                      label={t('rules.comparator')}
                      value={draft.definition.comparator ?? '>'}
                      onChange={(value) => setDefinition({ comparator: value as '>' | '<' })}
                      options={[
                        { value: '>', label: t('rules.comparator.above') },
                        { value: '<', label: t('rules.comparator.below') },
                      ]}
                    />
                    <Labelled label={`${t('rules.threshold')} (${unit.label})`}>
                      <input
                        type="number"
                        step="any"
                        value={unit.toShown(draft.definition.threshold ?? 0)}
                        onChange={(event) => setDefinition({ threshold: unit.toStored(Number(event.target.value)) })}
                      />
                    </Labelled>
                  </>
                ) : (
                  <Labelled label={t('rules.sigma')}>
                    <input
                      type="number"
                      step="0.1"
                      placeholder={t('rules.sigma.placeholder')}
                      value={draft.definition.sigma ?? 3}
                      onChange={(event) => setDefinition({ sigma: Number(event.target.value) })}
                    />
                  </Labelled>
                )}
              </>
            )}

            {draft.kind === 'heartbeat' && (
              <Labelled label={t('rules.staleAfter')}>
                <input
                  type="number"
                  placeholder={t('rules.staleAfter.placeholder')}
                  value={draft.definition.stale_after_seconds ?? 300}
                  onChange={(event) => setDefinition({ stale_after_seconds: Number(event.target.value) })}
                />
              </Labelled>
            )}
          </fieldset>

          <fieldset className="admin-rule-group">
            <legend>{t('rules.group.timing')}</legend>
            {/* A health rule's severity is its level: critical and warning are
                each their own criteria, so a single severity would contradict one
                of them. */}
            {draft.kind !== 'health' && (
              <SelectField
                layout="stacked"
                label={t('rules.severity')}
                value={draft.severity}
                onChange={(value) => setDraft({ ...draft, severity: value as Severity })}
                options={SEVERITIES.map((severity) => ({ value: severity, label: severityLabel(t, severity) }))}
              />
            )}
            <Labelled label={t('rules.forSeconds')} hint={t('rules.forSeconds.hint')}>
              <input
                type="number"
                placeholder={t('rules.forSeconds.placeholder')}
                value={draft.for_seconds}
                onChange={(event) => setDraft({ ...draft, for_seconds: Number(event.target.value) })}
              />
            </Labelled>
            <Labelled label={t('rules.escalate')} hint={t('rules.escalate.hint')}>
              <input
                type="number"
                placeholder={t('rules.escalate.placeholder')}
                value={draft.escalate_after_seconds}
                onChange={(event) => setDraft({ ...draft, escalate_after_seconds: Number(event.target.value) })}
              />
            </Labelled>
          </fieldset>

          <fieldset className="admin-fieldset">
            <legend>{t('rules.notify')}</legend>
            {channels.length === 0 ? (
              <p className="admin-empty">{t('rules.noChannels')}</p>
            ) : (
              channels.map((channel) => (
                <label key={channel.id} className="admin-check">
                  <input
                    type="checkbox"
                    checked={draft.channel_ids.includes(channel.id)}
                    onChange={(event) =>
                      setDraft((current) => ({
                        ...current,
                        channel_ids: event.target.checked
                          ? [...current.channel_ids, channel.id]
                          : current.channel_ids.filter((id) => id !== channel.id),
                      }))
                    }
                  />
                  {channel.name} <span className="admin-faint">({channel.kind})</span>
                </label>
              ))
            )}
          </fieldset>

          <button className="button button-primary" type="submit" disabled={busy}>
            {busy ? t('settings.saving') : editing === null ? t('rules.add') : t('rules.save')}
          </button>
          {editing !== null && (
            <button
              type="button"
              className="button"
              onClick={() => {
                setEditing(null)
                setDraft(blankRule())
              }}
            >
              {t('incidents.cancel')}
            </button>
          )}
        </form>
      </RequirePermission>

      {rules.length > 0 && (
        <div className="registry-toolbar">
          <NameSearch label={t('rules.search')} />
        </div>
      )}

      {rules.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('rules.empty')}
        </ListEmpty>
      ) : filteredRules.length === 0 ? (
        <p className="admin-empty">{t('list.filter.none')}</p>
      ) : (
        <>
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                {ruleHeader('name', t('admin.column.name'))}
                {ruleHeader('kind', t('rules.column.kind'))}
                {ruleHeader('target', t('rules.column.target'))}
                <th scope="col">{t('rules.column.condition')}</th>
                {ruleHeader('for', t('rules.column.for'))}
                <th scope="col">{t('rules.column.channels')}</th>
                <th scope="col">{t('rules.column.lastDay')}</th>
                <th scope="col" className="admin-sticky-end">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shownRules.map((rule) => (
                <tr key={rule.id} className={rule.enabled ? undefined : 'admin-row-off'}>
                  <td>
                    {ruleTitle(t, rule.name)}
                    {/* Said here rather than in a column of its own: it is true
                        of a handful of rows and only until somebody edits them. */}
                    {rule.origin === 'automatic' && (
                      <span className="admin-origin" title={t('origin.automatic.hint')}>
                        {t('origin.automatic')}
                      </span>
                    )}
                  </td>
                  <td>{t(`rules.kind.${rule.kind}`)}</td>
                  <td>
                    {rule.kind === 'health'
                        ? describeHealthTarget(t, rule)
                        : `${rule.service}${rule.environment ? ` · ${rule.environment}` : ''}${
                          rule.operation ? ` · ${rule.operation}` : ''
                        }`}
                  </td>
                  <td className="num">{describeCondition(t, rule)}</td>
                  <td className="num">{formatSpan(rule.for_seconds)}</td>
                  <td>{channelNames(rule.channel_ids, channels)}</td>
                  <td className="admin-faint">
                    {rule.kind === 'health' ? (
                      t('rules.health.noPreview')
                    ) : previews[rule.id] === undefined ? (
                      <button type="button" className="button" onClick={() => void preview(rule)}>
                        {t('rules.preview')}
                      </button>
                    ) : previews[rule.id] === 'loading' ? (
                      t('rules.replaying')
                    ) : (
                      <PreviewResult
                        text={describePreview(t, rule, previews[rule.id] as RulePreview)}
                        preview={previews[rule.id] as RulePreview}
                        // The week is offered where the series reaches back that
                        // far; a synthetic check keeps its last thousand runs.
                        onWeek={rule.kind !== 'synthetic' && (previews[rule.id] as RulePreview).days !== 7 ? () => void preview(rule, 7) : undefined}
                      />
                    )}
                  </td>
                  <td className="admin-sticky-end">
                    <div className="admin-actions">
                      <RequirePermission permission="alerts:write">
                        <button type="button" className="button" onClick={() => void toggle(rule)}>
                          {rule.enabled ? t('users.disable') : t('users.enable')}
                        </button>
                        <button type="button" className="button" onClick={() => edit(rule)}>
                          {t('rules.edit')}
                        </button>
                        <button type="button" className="button" onClick={() => void remove(rule)}>
                          {t('admin.delete')}
                        </button>
                      </RequirePermission>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <Pager page={rulePage} />
        </>
      )}
    </div>
  )
}

/** A rule metric by name; one the console does not know is shown as stored. */
function metricWords(t: (key: string) => string, metric: AlertMetric | undefined): string {
  return metric && UNIT[metric] ? t(`alert.metric.${metric}`) : (metric ?? 'value')
}

/** The condition in the words the rule was written in, so the table can be read
 *  without opening each rule. */
function describeCondition(
  t: (key: string, params?: Record<string, string | number>) => string,
  rule: AlertRule,
): string {
  const { metric, comparator, threshold, sigma, stale_after_seconds } = rule.definition
  switch (rule.kind) {
    case 'threshold':
      return t('rules.condition.threshold', {
        metric: metricWords(t, metric),
        comparator: comparator ?? '>',
        threshold: metric && UNIT[metric] ? formatAmount(UNIT[metric].toShown(threshold ?? 0)) + UNIT[metric].label : String(threshold ?? 0),
      })
    case 'baseline_deviation':
      return t('rules.condition.baseline', { metric: metricWords(t, metric), sigma: sigma ?? 3 })
    case 'heartbeat':
      return t('rules.condition.heartbeat', { span: formatSpan(stale_after_seconds ?? 300) })
    case 'synthetic':
      return t('rules.condition.synthetic', { threshold: Math.round((threshold || 1) * 10000) / 100 })
    case 'log_match':
      return t('rules.condition.log', {
        query: [
          rule.definition.search && `“${rule.definition.search}”`,
          rule.definition.level && `${rule.definition.level}+`,
          ...Object.entries(rule.definition.attributes ?? {}).map(([key, value]) => `${key}=${value}`),
        ]
          .filter(Boolean)
          .join(' · '),
        comparator: comparator ?? '>',
        threshold: threshold ?? 0,
      })
    case 'health':
      return [
        rule.definition.critical && `${t('rules.health.critical')}: ${describeCriteria(t, rule.definition.critical)}`,
        rule.definition.warning && `${t('rules.health.warning')}: ${describeCriteria(t, rule.definition.warning)}`,
      ]
        .filter(Boolean)
        .join(' · ')
    default:
      return ''
  }
}

/** What a health rule is applied to, in words: every transaction of shop,
 *  every tier of checkout. */
function describeHealthTarget(
  t: (key: string, params?: Record<string, string | number>) => string,
  rule: AlertRule,
): string {
  const scope = rule.definition.scope ?? 'service'
  const parts = [t(`rules.health.target.${scope}`)]
  if (rule.operation) parts.push(rule.operation)
  if (rule.service) parts.push(rule.service)
  if (rule.definition.application) parts.push(t('rules.health.target.app', { name: rule.definition.application }))
  if (rule.environment) parts.push(rule.environment)
  return parts.join(' · ')
}

function channelNames(ids: number[], channels: NotificationChannel[]): string {
  if (ids.length === 0) return '—'
  return ids
    .map((id) => channels.find((channel) => channel.id === id)?.name ?? `#${id}`)
    .join(', ')
}

/** The replay's sentence, the strip of where each episode began, and the way
 *  to ask the same question of the whole week. */
function PreviewResult({ text, preview, onWeek }: { text: string; preview: RulePreview; onWeek?: () => void }) {
  const t = useT()
  const marks = preview.marks ?? []
  return (
    <div className="rule-preview">
      <span>{text}</span>
      {marks.length > 0 && (
        <svg className="rule-preview-strip" viewBox="0 0 100 10" preserveAspectRatio="none" aria-hidden="true">
          <line x1="0" y1="5" x2="100" y2="5" />
          {marks.map((mark, index) => (
            <rect key={index} x={Math.min(99, mark * 100)} y="0" width="1" height="10" />
          ))}
        </svg>
      )}
      {onWeek && (
        <button type="button" className="button" onClick={onWeek}>
          {t('rules.preview.week')}
        </button>
      )}
    </div>
  )
}

/** A control with its name above it, and what the number means under it —
 *  outside the label, so the name stays the name and the hint is read as its
 *  description. */
function Labelled({ label, hint, children }: { label: string; hint?: string; children: ReactElement<{ 'aria-describedby'?: string }> }) {
  const id = useId()
  return (
    <div className="field field-stacked admin-rule-field">
      <label className="field field-stacked">
        <span className="field-label">{label}</span>
        {hint ? cloneElement(children, { 'aria-describedby': id }) : children}
      </label>
      {hint && (
        <span className="admin-rule-hint" id={id}>
          {hint}
        </span>
      )}
    </div>
  )
}
