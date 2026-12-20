import { ADMIN_GROUPS } from '../routes/admin/adminNav'

/*
 * Every setting the console has, findable from the command palette.
 *
 * Fourteen admin screens and five account tabs hide forty-odd settings; "where
 * is retention" should be Ctrl-K and a word, not a tour of the sidebar. An
 * entry goes to the screen and, with a #fragment, to the field itself: the
 * page focuses and flashes it (ui/useFieldTarget).
 *
 * Values only; labels are catalogue keys resolved when the palette opens.
 */

export interface SettingEntry {
  id: string
  labelKey: string
  /** The screen it lives on, as a catalogue key, shown beside the label. */
  whereKey: string
  to: string
  permission?: string
  keywords?: string[]
}

const SETTINGS = 'admin.tab.settings'
const ACCOUNT = 'accountPage.title'

export const SETTING_ENTRIES: readonly SettingEntry[] = [
  ...ADMIN_GROUPS.flatMap((group) =>
    group.tabs.map((tab) => ({ id: `admin:${tab.to}`, labelKey: tab.labelKey, whereKey: 'admin.title', to: tab.to, permission: tab.permission, keywords: [tab.to] })),
  ),
  { id: 'setting:instance-name', labelKey: 'settings.instanceName', whereKey: SETTINGS, to: '/admin/settings#instance-name', permission: 'settings:read', keywords: ['name', 'title'] },
  { id: 'setting:default-env', labelKey: 'settings.defaultEnv', whereKey: SETTINGS, to: '/admin/settings#default-env', permission: 'settings:read', keywords: ['environment', 'env'] },
  { id: 'setting:notify-language', labelKey: 'settings.notifyLanguage', whereKey: SETTINGS, to: '/admin/settings#notify-language', permission: 'settings:read', keywords: ['telegram', 'slack', 'email', 'language'] },
  { id: 'setting:otlp-http', labelKey: 'settings.otlpHttp', whereKey: SETTINGS, to: '/admin/settings#otlp-http', permission: 'settings:read', keywords: ['endpoint', '4318', 'otlp'] },
  { id: 'setting:otlp-grpc', labelKey: 'settings.otlpGrpc', whereKey: SETTINGS, to: '/admin/settings#otlp-grpc', permission: 'settings:read', keywords: ['endpoint', '4317', 'otlp'] },
  { id: 'setting:data-collectors', labelKey: 'settings.dataCollectors', whereKey: SETTINGS, to: '/admin/settings#data-collectors', permission: 'settings:read', keywords: ['user.id', 'tenant', 'business'] },
  { id: 'setting:raw-days', labelKey: 'settings.rawDays', whereKey: SETTINGS, to: '/admin/settings#raw-days', permission: 'settings:read', keywords: ['retention', 'ttl', 'disk', 'days'] },
  { id: 'setting:rollup-days', labelKey: 'settings.rollupDays', whereKey: SETTINGS, to: '/admin/settings#rollup-days', permission: 'settings:read', keywords: ['retention', 'ttl', 'rollup'] },
  { id: 'setting:per-pillar', labelKey: 'settings.perPillar', whereKey: SETTINGS, to: '/admin/settings#traces-hot', permission: 'settings:read', keywords: ['retention', 'logs', 'metrics', 'traces'] },
  { id: 'account:language', labelKey: 'preferences.language', whereKey: ACCOUNT, to: '/account#pref-language', keywords: ['language', 'til', 'язык'] },
  { id: 'account:theme', labelKey: 'preferences.theme', whereKey: ACCOUNT, to: '/account#pref-theme', keywords: ['dark', 'light', 'night', 'day', 'theme'] },
  { id: 'account:density', labelKey: 'preferences.density', whereKey: ACCOUNT, to: '/account#pref-density', keywords: ['compact', 'density'] },
  { id: 'account:chart-tables', labelKey: 'preferences.chartTables', whereKey: ACCOUNT, to: '/account#pref-chart-tables', keywords: ['table', 'chart', 'csv', 'jadval', 'таблица'] },
  { id: 'account:motion', labelKey: 'preferences.motion', whereKey: ACCOUNT, to: '/account#pref-motion', keywords: ['animation', 'motion', 'reduce'] },
  { id: 'account:clock', labelKey: 'preferences.hourCycle', whereKey: ACCOUNT, to: '/account#pref-time-group', keywords: ['12', '24', 'am', 'pm', 'clock'] },
  { id: 'account:zone', labelKey: 'preferences.timeZone', whereKey: ACCOUNT, to: '/account#pref-time-group', keywords: ['utc', 'timezone', 'zone'] },
  { id: 'account:home', labelKey: 'preferences.home', whereKey: ACCOUNT, to: '/account?tab=workspace#pref-work', keywords: ['home', 'start', 'open'] },
  { id: 'account:range', labelKey: 'preferences.range', whereKey: ACCOUNT, to: '/account?tab=workspace#pref-work', keywords: ['window', 'range'] },
  { id: 'account:notify', labelKey: 'accountPage.tab.notifications', whereKey: ACCOUNT, to: '/account?tab=notifications', keywords: ['desktop', 'notification', 'quiet', 'severity'] },
  { id: 'account:quiet', labelKey: 'preferences.quiet', whereKey: ACCOUNT, to: '/account?tab=notifications#pref-notify', keywords: ['quiet', 'night', 'do not disturb', 'dnd'] },
  { id: 'account:password', labelKey: 'accountPage.password.title', whereKey: ACCOUNT, to: '/account?tab=security', keywords: ['password', 'parol', 'пароль'] },
  { id: 'account:sessions', labelKey: 'accountPage.sessions.title', whereKey: ACCOUNT, to: '/account?tab=security', keywords: ['sessions', 'sign out', 'devices'] },
]

/** The entries this principal may open: a setting it cannot read is not
 *  offered, as the sidebar does not offer the screen. */
export function settingEntries(can: (permission: string) => boolean): SettingEntry[] {
  return SETTING_ENTRIES.filter((entry) => !entry.permission || can(entry.permission))
}
