import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { ApiError, getApplications, getPreferences, setPreferences } from '../lib/api'
import type { UserPreferences } from '../lib/api'
import { RANGE_PRESETS, REFRESH_OPTIONS, resolveRange, rangeById } from '../lib/timeRange'
import { LOCALE_NAMES } from '../i18n/i18n'
import { useTheme } from '../shell/ThemeProvider'
import type { ThemeChoice } from '../shell/skyclock'
import { useOptionalQueryState } from '../state/query'
import { SelectField } from '../ui/Field'
import { useToast } from '../ui/Toast'
import type { Locale } from '../i18n/i18n'

/*
 * How this person likes the console, kept on the account so it follows them to
 * another browser. Empty is the console's own default.
 */

export function AccountPreferences() {
  const { t, locale, setLocale, locales } = useI18n()
  const { choice, setChoice, available } = useTheme()
  const environments = useOptionalQueryState()?.environments ?? []
  const toast = useToast()
  const [prefs, setPrefs] = useState<UserPreferences | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const applications = useResource(
    (signal) => getApplications(resolveRange(rangeById('24h')), signal).catch(() => null),
    [],
    0,
  )

  useEffect(() => {
    const controller = new AbortController()
    getPreferences(controller.signal)
      .then(setPrefs)
      .catch((failure) => {
        if (!controller.signal.aborted) setError(failure instanceof ApiError ? failure.message : t('preferences.error'))
      })
    return () => controller.abort()
  }, [t])

  if (error) {
    return (
      <div className="admin-panel">
        <h2 className="account-page-heading">{t('preferences.title')}</h2>
        <p className="admin-note">{error}</p>
      </div>
    )
  }
  if (!prefs) return null

  const set = (key: keyof UserPreferences, value: string) => setPrefs({ ...prefs, [key]: value })
  const none = { value: '', label: t('preferences.default') }

  async function save(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const saved = await setPreferences({ ...prefs, language: locale, theme: choice })
      setPrefs(saved)
      if (saved.density) document.documentElement.dataset.density = saved.density
      else delete document.documentElement.dataset.density
      toast.ok(t('preferences.saved'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('preferences.error'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="admin-panel">
      <h2 className="account-page-heading">{t('preferences.title')}</h2>
      <p className="admin-note">{t('preferences.note')}</p>
      <form data-guard className="preferences-form" onSubmit={save}>
        <SelectField
          layout="stacked"
          label={t('preferences.language')}
          value={locale}
          onChange={(value) => setLocale(value as Locale)}
          options={locales.map((name) => ({ value: name, label: LOCALE_NAMES[name] }))}
        />
        {available && (
          <SelectField
            layout="stacked"
            label={t('preferences.theme')}
            value={choice}
            onChange={(value) => setChoice(value as ThemeChoice)}
            options={[
              { value: 'auto', label: t('shell.theme.auto') },
              { value: 'day', label: t('shell.theme.day') },
              { value: 'night', label: t('shell.theme.night') },
            ]}
          />
        )}
        <SelectField
          layout="stacked"
          label={t('preferences.home')}
          value={prefs.home_application ?? ''}
          onChange={(value) => set('home_application', value)}
          options={[
            { value: '', label: t('preferences.home.list') },
            ...(applications.data?.applications ?? []).map((app) => ({ value: app.name, label: app.name })),
          ]}
        />
        <SelectField
          layout="stacked"
          label={t('preferences.range')}
          value={prefs.time_range ?? ''}
          onChange={(value) => set('time_range', value)}
          options={[none, ...RANGE_PRESETS.map((preset) => ({ value: preset.id, label: t(`range.${preset.id}`) }))]}
        />
        <SelectField
          layout="stacked"
          label={t('preferences.refresh')}
          value={prefs.refresh ?? ''}
          onChange={(value) => set('refresh', value)}
          options={[none, ...REFRESH_OPTIONS.map((option) => ({ value: option.id, label: option.id }))]}
        />
        <SelectField
          layout="stacked"
          label={t('preferences.environment')}
          value={prefs.environment ?? ''}
          onChange={(value) => set('environment', value)}
          options={[none, ...environments.map((name) => ({ value: name, label: name }))]}
        />
        <SelectField
          layout="stacked"
          label={t('preferences.density')}
          value={prefs.density ?? ''}
          onChange={(value) => set('density', value)}
          options={[
            { value: '', label: t('preferences.density.comfortable') },
            { value: 'compact', label: t('preferences.density.compact') },
          ]}
        />
        <button className="button button-primary" type="submit" disabled={busy}>
          {t('preferences.save')}
        </button>
      </form>
    </div>
  )
}
