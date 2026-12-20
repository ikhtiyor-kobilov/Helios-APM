import { useCallback, useEffect, useRef, useState } from 'react'

import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { ApiError, getApplications, getPreferences, setPreferences } from '../lib/api'
import type { UserPreferences } from '../lib/api'
import { knownZones, timeOf, zoneOffset } from '../lib/clock'
import { applyPreferences, patchPreferences } from '../lib/preferences'
import { RANGE_PRESETS, REFRESH_OPTIONS, resolveRange, rangeById } from '../lib/timeRange'
import { LOCALE_NAMES } from '../i18n/i18n'
import { useTheme } from '../shell/ThemeProvider'
import type { ThemeChoice } from '../shell/skyclock'
import { SEVERITY_ORDER } from '../shell/desktopNotify'
import { severityLabel } from '../lib/severity'
import { useOptionalQueryState } from '../state/query'
import { ChoiceCards } from '../ui/ChoiceCards'
import { SelectField } from '../ui/Field'
import { Switch } from '../ui/Switch'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import type { Locale } from '../i18n/i18n'

/*
 * How this person likes the console, kept on the account so it follows them to
 * another browser. Empty is the console's own default.
 *
 * Every control saves itself as it changes. The page used to apply the
 * language and the theme at once and hold the other five for a Save button,
 * so nobody could tell which of their changes had been kept; now each one
 * says "Saved" beside itself, and there is no button to forget.
 */

type SaveState = { key: string; state: 'saving' | 'saved' } | null

/** The account's preferences, and a save that writes one change at a time. */
function usePreferences() {
  const { t } = useI18n()
  const toast = useToast()
  const [prefs, setPrefs] = useState<UserPreferences | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [status, setStatus] = useState<SaveState>(null)
  // The copy a refused save puts back.
  const latest = useRef<UserPreferences | null>(null)
  latest.current = prefs

  useEffect(() => {
    const controller = new AbortController()
    getPreferences(controller.signal)
      .then(setPrefs)
      .catch((failure) => {
        if (!controller.signal.aborted) setError(failure instanceof ApiError ? failure.message : t('preferences.error'))
      })
    return () => controller.abort()
  }, [t])

  const save = useCallback(
    async (key: string, patch: Partial<UserPreferences>) => {
      // Shown at once; put back if the server refuses.
      const before = latest.current
      setPrefs({ ...before, ...patch })
      setStatus({ key, state: 'saving' })
      try {
        setPrefs(await patchPreferences(patch))
        setStatus({ key, state: 'saved' })
      } catch (failure) {
        setPrefs(before)
        setStatus(null)
        toast.error(failure instanceof ApiError ? failure.message : t('preferences.error'))
      }
    },
    [t, toast],
  )

  return { prefs, setPrefs, error, status, save }
}

/** "Saving…" then "✓ Saved" beside the control that changed, read out politely. */
function SaveMark({ status, field }: { status: SaveState; field: string }) {
  const { t } = useI18n()
  const mine = status?.key === field ? status.state : null
  return (
    <span className={`save-mark${mine === 'saved' ? ' save-mark-done' : ''}`} role="status" aria-live="polite">
      {mine === 'saving' ? t('preferences.saving') : mine === 'saved' ? `✓ ${t('preferences.saved.short')}` : ''}
    </span>
  )
}

function Failed({ error }: { error: string }) {
  return <p className="admin-error" role="alert">{error}</p>
}

/** The console in miniature, in one theme and one density. */
function Sketch({ theme, compact = false, still = false }: { theme: 'night' | 'day'; compact?: boolean; still?: boolean }) {
  return (
    <span className={`sketch sketch-${theme}${compact ? ' sketch-compact' : ''}${still ? ' sketch-still' : ''}`}>
      <span className="sketch-rail" />
      <span className="sketch-main">
        <span className="sketch-row" />
        <span className="sketch-row" />
        <span className="sketch-row" />
        <span className="sketch-row" />
      </span>
    </span>
  )
}

/** Language, theme, density, motion and how a time is written. */
export function AppearancePreferences() {
  const { t, locale, setLocale, locales } = useI18n()
  const { choice, setChoice, available } = useTheme()
  const confirm = useConfirm()
  const toast = useToast()
  const { prefs, setPrefs, error, status, save } = usePreferences()

  if (error) return <Failed error={error} />
  if (!prefs) return null

  // The theme on screen decides which density drawing is shown.
  const shown: 'night' | 'day' = document.documentElement.dataset.theme === 'day' ? 'day' : 'night'
  const sample = new Date()

  async function resetAll() {
    const yes = await confirm({
      title: t('preferences.reset.title'),
      body: t('preferences.reset.body'),
      confirmLabel: t('preferences.reset'),
    })
    if (!yes) return
    try {
      // Stars and saved searches are kept: they are lists somebody built, not
      // preferences.
      const fresh = await getPreferences()
      const saved = await setPreferences({
        ...(fresh.watchlist ? { watchlist: fresh.watchlist } : {}),
        ...(fresh.saved_searches ? { saved_searches: fresh.saved_searches } : {}),
      })
      applyPreferences(saved)
      setChoice('auto')
      setPrefs(saved)
      toast.ok(t('preferences.reset.done'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('preferences.error'))
    }
  }

  return (
    <div className="pref-stack">
      <section className="pref-group" aria-labelledby="pref-look">
        <header className="pref-group-head">
          <h2 id="pref-look" className="account-page-heading">{t('preferences.group.look')}</h2>
          <p className="admin-note">{t('preferences.note')}</p>
        </header>
        <div className="pref-row" id="pref-language">
          <SelectField
            layout="stacked"
            label={t('preferences.language')}
            value={locale}
            onChange={(value) => {
              setLocale(value as Locale)
              void save('language', { language: value })
            }}
            options={locales.map((name) => ({ value: name, label: LOCALE_NAMES[name] }))}
          />
          <SaveMark status={status} field="language" />
        </div>
        {available && (
          <div className="pref-row" id="pref-theme">
            <ChoiceCards
              legend={t('preferences.theme')}
              value={choice}
              onChange={(value) => {
                setChoice(value as ThemeChoice)
                void save('theme', { theme: value })
              }}
              choices={[
                {
                  value: 'auto',
                  label: t('shell.theme.auto'),
                  hint: t('preferences.theme.auto.hint'),
                  preview: (
                    <span className="sketch-split">
                      <Sketch theme="day" />
                      <Sketch theme="night" />
                    </span>
                  ),
                },
                { value: 'day', label: t('shell.theme.day'), preview: <Sketch theme="day" /> },
                { value: 'night', label: t('shell.theme.night'), preview: <Sketch theme="night" /> },
              ]}
            />
            <SaveMark status={status} field="theme" />
          </div>
        )}
        <div className="pref-row" id="pref-density">
          <ChoiceCards
            legend={t('preferences.density')}
            value={prefs.density || 'comfortable'}
            onChange={(value) => void save('density', { density: value === 'comfortable' ? '' : value })}
            choices={[
              { value: 'comfortable', label: t('preferences.density.comfortable'), hint: t('preferences.density.comfortable.hint'), preview: <Sketch theme={shown} /> },
              { value: 'compact', label: t('preferences.density.compact'), hint: t('preferences.density.compact.hint'), preview: <Sketch theme={shown} compact /> },
            ]}
          />
          <SaveMark status={status} field="density" />
        </div>
        <div className="pref-row" id="pref-motion">
          <Switch
            label={t('preferences.motion')}
            hint={t('preferences.motion.hint')}
            checked={prefs.motion === 'reduce'}
            onChange={(on) => void save('motion', { motion: on ? 'reduce' : '' })}
          />
          <SaveMark status={status} field="motion" />
        </div>
        <div className="pref-row" id="pref-chart-tables">
          <Switch
            label={t('preferences.chartTables')}
            hint={t('preferences.chartTables.hint')}
            checked={prefs.chart_tables === 'show'}
            onChange={(on) => void save('chart_tables', { chart_tables: on ? 'show' : '' })}
          />
          <SaveMark status={status} field="chart_tables" />
        </div>
      </section>

      <section className="pref-group" id="pref-time-group" aria-labelledby="pref-time">
        <header className="pref-group-head">
          <h2 id="pref-time" className="account-page-heading">{t('preferences.group.time')}</h2>
        </header>
        <div className="pref-row">
          <ChoiceCards
            legend={t('preferences.hourCycle')}
            value={prefs.hour_cycle || 'h23'}
            onChange={(value) => void save('hour_cycle', { hour_cycle: value === 'h23' ? '' : value })}
            choices={[
              { value: 'h23', label: t('preferences.hourCycle.h23'), preview: <span className="sketch-time">14:05</span> },
              { value: 'h12', label: t('preferences.hourCycle.h12'), preview: <span className="sketch-time">2:05 PM</span> },
            ]}
          />
          <SaveMark status={status} field="hour_cycle" />
        </div>
        <div className="pref-row">
          <SelectField
            layout="stacked"
            label={t('preferences.timeZone')}
            value={prefs.time_zone || 'local'}
            onChange={(value) => void save('time_zone', { time_zone: value === 'local' ? '' : value })}
            options={[
              { value: 'local', label: t('preferences.timeZone.local', { zone: Intl.DateTimeFormat().resolvedOptions().timeZone }) },
              { value: 'utc', label: 'UTC' },
              ...zoneOptions(prefs.time_zone),
            ]}
          />
          <SaveMark status={status} field="time_zone" />
        </div>
        <p className="admin-note">{t('preferences.time.sample', { time: timeOf(sample, true) })}</p>
      </section>

      <section className="pref-group pref-group-quiet">
        <button type="button" className="button" onClick={() => void resetAll()}>
          {t('preferences.reset')}
        </button>
        <p className="admin-note">{t('preferences.reset.hint')}</p>
      </section>
    </div>
  )
}

/** Where the console opens, and on what window. */
export function WorkspacePreferences() {
  const { t } = useI18n()
  const environments = useOptionalQueryState()?.environments ?? []
  const { prefs, error, status, save } = usePreferences()
  const applications = useResource(
    (signal) => getApplications(resolveRange(rangeById('24h')), signal).catch(() => null),
    [],
    0,
  )

  if (error) return <Failed error={error} />
  if (!prefs) return null
  const none = { value: '', label: t('preferences.default') }

  const fields: { key: keyof UserPreferences; label: string; hint: string; options: { value: string; label: string }[] }[] = [
    {
      key: 'home_application',
      label: t('preferences.home'),
      hint: t('preferences.home.hint'),
      options: [{ value: '', label: t('preferences.home.list') }, ...(applications.data?.applications ?? []).map((app) => ({ value: app.name, label: app.name }))],
    },
    {
      key: 'time_range',
      label: t('preferences.range'),
      hint: t('preferences.range.hint'),
      options: [none, ...RANGE_PRESETS.map((preset) => ({ value: preset.id, label: t(`range.${preset.id}`) }))],
    },
    {
      key: 'refresh',
      label: t('preferences.refresh'),
      hint: t('preferences.refresh.hint'),
      options: [none, ...REFRESH_OPTIONS.map((option) => ({ value: option.id, label: option.id }))],
    },
    {
      key: 'environment',
      label: t('preferences.environment'),
      hint: t('preferences.environment.hint'),
      options: [none, ...environments.map((name) => ({ value: name, label: name }))],
    },
  ]

  return (
    <section className="pref-group" aria-labelledby="pref-work">
      <header className="pref-group-head">
        <h2 id="pref-work" className="account-page-heading">{t('preferences.group.workspace')}</h2>
        <p className="admin-note">{t('preferences.workspace.note')}</p>
      </header>
      {fields.map((field) => (
        <div className="pref-line" key={field.key}>
          <div className="pref-line-text">
            <p className="pref-line-hint">{field.hint}</p>
          </div>
          <div className="pref-row">
            <SelectField
              layout="stacked"
              label={field.label}
              value={(prefs[field.key] as string | undefined) ?? ''}
              onChange={(value) => void save(field.key, { [field.key]: value })}
              options={field.options}
            />
            <SaveMark status={status} field={field.key} />
          </div>
        </div>
      ))}
    </section>
  )
}

/** Which incidents pop up on the desktop, and the hours nothing does. */
export function NotificationPreferences() {
  const { t } = useI18n()
  const { prefs, error, status, save } = usePreferences()

  if (error) return <Failed error={error} />
  if (!prefs) return null
  const quiet = Boolean(prefs.quiet_from && prefs.quiet_to)

  return (
    <section className="pref-group" aria-labelledby="pref-notify">
      <header className="pref-group-head">
        <h2 id="pref-notify" className="account-page-heading">{t('preferences.group.notify')}</h2>
        <p className="admin-note">{t('preferences.notify.note')}</p>
      </header>
      <div className="pref-row">
        <SelectField
          layout="stacked"
          label={t('preferences.notify.min')}
          value={prefs.notify_min_severity ?? ''}
          onChange={(value) => void save('notify_min_severity', { notify_min_severity: value })}
          options={[
            { value: '', label: t('preferences.notify.min.all') },
            ...SEVERITY_ORDER.slice(1).map((severity) => ({ value: severity, label: t('preferences.notify.min.from', { severity: severityLabel(t, severity) }) })),
          ]}
        />
        <SaveMark status={status} field="notify_min_severity" />
      </div>
      <div className="pref-row">
        <Switch
          label={t('preferences.quiet')}
          hint={t('preferences.quiet.hint')}
          checked={quiet}
          onChange={(on) => void save('quiet', on ? { quiet_from: '22:00', quiet_to: '07:00' } : { quiet_from: '', quiet_to: '' })}
        />
        <SaveMark status={status} field="quiet" />
      </div>
      {quiet && (
        <div className="pref-row pref-times">
          <label className="field field-stacked">
            <span className="field-label">{t('preferences.quiet.from')}</span>
            <input
              type="time"
              value={prefs.quiet_from}
              onChange={(event) => event.target.value && void save('quiet_from', { quiet_from: event.target.value })}
            />
          </label>
          <label className="field field-stacked">
            <span className="field-label">{t('preferences.quiet.to')}</span>
            <input
              type="time"
              value={prefs.quiet_to}
              onChange={(event) => event.target.value && void save('quiet_to', { quiet_to: event.target.value })}
            />
          </label>
          <SaveMark status={status} field={status?.key === 'quiet_to' ? 'quiet_to' : 'quiet_from'} />
        </div>
      )}
    </section>
  )
}

/** Every zone the browser knows, as "Asia/Tashkent (+05:00)": the offset is
 *  what a reader checks, the name is what they type into the filter. A saved
 *  zone this browser does not list still shows, so the field never reads blank. */
let zoneList: { value: string; label: string }[] | undefined

function zoneLabel(name: string, now: Date) {
  return { value: name, label: `${name.replaceAll('_', ' ')} (${zoneOffset(name, now)})` }
}

function zoneOptions(saved: string | undefined) {
  const now = new Date()
  // Four hundred offsets are worth working out once, not on every keystroke.
  zoneList ??= knownZones()
    .filter((name) => name !== 'UTC')
    .map((name) => zoneLabel(name, now))
  if (saved && saved !== 'local' && saved !== 'utc' && !zoneList.some((z) => z.value === saved)) {
    return [zoneLabel(saved, now), ...zoneList]
  }
  return zoneList
}
