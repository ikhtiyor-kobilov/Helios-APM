import { settingEntries } from './settingsIndex'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { LOCALE_NAMES } from '../i18n/i18n'
import { OPEN_KEYS_EVENT } from './shortcuts'
import { useDialog } from '../ui/useDialog'
import { groupPalette, moveHighlight, rankPalette } from './palette'
import { readRecent } from './recent'
import type { PaletteItem } from './palette'
import './palette.css'

/*
 * The command palette.
 *
 * It exists because this console has grown eleven pages and a service list
 * that is longer than the sidebar: reaching "checkout" used to mean loading
 * the service list and scanning it. Ctrl-K, three letters, Enter.
 *
 * It navigates and switches language, and it does not act on infrastructure.
 * A palette that can silence an alert from a fuzzy match is a palette that
 * silences the wrong alert; anything with consequences stays on the page that
 * explains it.
 */

export function CommandPalette() {
  const navigate = useNavigate()
  const { search } = useLocation()
  const { can } = useAuth()
  const { services, health } = useQueryState()
  const { t, locale, setLocale, locales } = useI18n()

  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [highlight, setHighlight] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const baseID = useId()
  const listID = `${baseID}-list`

  const items = useMemo<PaletteItem[]>(() => {
    const pillars = health.data?.pillars
    const pages: PaletteItem[] = [
      // The map is always one application's, so the way to it is the
      // applications; the services list lives at /services.
      { id: 'page:/applications', group: 'pages', label: t('nav.applications'), to: '/applications', keywords: ['/applications', 'map', 'topology'] },
      { id: 'page:/services', group: 'pages', label: t('nav.services'), to: '/services', keywords: ['/services'] },
      { id: 'page:/transactions', group: 'pages', label: t('nav.transactions'), to: '/transactions', keywords: ['/transactions', 'business transactions', 'bt'] },
      { id: 'page:/tiers', group: 'pages', label: t('nav.tiers'), to: '/tiers', keywords: ['/tiers', 'nodes', 'instances', 'pods'] },
      { id: 'page:/databases', group: 'pages', label: t('nav.databases'), to: '/databases', keywords: ['/databases', 'sql', 'queries', 'remote', 'cache', 'broker', 'http'] },
      { id: 'page:/errors', group: 'pages', label: t('nav.errors'), to: '/errors', keywords: ['/errors', 'exceptions'] },
      { id: 'page:/performance', group: 'pages', label: t('nav.performance'), to: '/performance', keywords: ['/performance', 'baseline', 'anomalies'] },
      { id: 'page:/traces', group: 'pages', label: t('nav.traces'), to: '/traces', keywords: ['/traces'] },
      ...(!pillars || pillars.logs
        ? [{ id: 'page:/logs', group: 'pages' as const, label: t('nav.logs'), to: '/logs', keywords: ['/logs'] }]
        : []),
      { id: 'page:/changes', group: 'pages', label: t('nav.changes'), to: '/changes' },
      ...(can('telemetry:read')
        ? [{ id: 'page:/events', group: 'pages' as const, label: t('nav.events'), to: '/events', keywords: ['/events', 'timeline'] }]
        : []),
      ...(can('alerts:read')
        ? [{ id: 'page:/alerts', group: 'pages' as const, label: t('nav.alerts'), to: '/alerts' }]
        : []),
      ...(can('incidents:read')
        ? [{ id: 'page:/incidents', group: 'pages' as const, label: t('nav.incidents'), to: '/incidents' }]
        : []),
      { id: 'page:/tv', group: 'pages', label: t('tv.title'), to: '/tv', keywords: ['/tv', 'tv', 'wall', 'noc', 'kiosk', 'fullscreen'] },
      { id: 'page:/setup', group: 'pages', label: t('nav.setup'), to: '/setup' },
      { id: 'page:/guide', group: 'pages', label: t('guide.title'), to: '/guide' },
      { id: 'page:/glossary', group: 'pages', label: t('glossary.title'), to: '/glossary' },
      { id: 'page:/whats-new', group: 'pages', label: t('whatsnew.title'), to: '/whats-new' },
      ...(can('users:read')
        ? [{ id: 'page:/admin', group: 'pages' as const, label: t('nav.admin'), to: '/admin' }]
        : []),
    ]

    const serviceItems: PaletteItem[] = (services.data?.services ?? []).map((service) => ({
      id: `service:${service.name}`,
      group: 'services',
      label: service.name,
      to: `/services/${encodeURIComponent(service.name)}`,
    }))

    const actions: PaletteItem[] = locales
      .filter((code) => code !== locale)
      .map((code) => ({
        id: `locale:${code}`,
        group: 'actions',
        label: `${t('shell.language')}: ${LOCALE_NAMES[code]}`,
        keywords: [code, LOCALE_NAMES[code]],
        action: () => setLocale(code),
      }))
    actions.push({
      id: 'action:keys',
      group: 'actions',
      label: t('keys.title'),
      keywords: ['keyboard', 'shortcuts', 'hotkeys', '?'],
      action: () => window.dispatchEvent(new Event(OPEN_KEYS_EVENT)),
    })

    // Read when the palette opens, so the list is the pages visited up to now.
    const recent: PaletteItem[] = open
      ? readRecent().map((page) => ({
          id: `recent:${page.path}`,
          group: 'recent',
          label: page.literal ? page.label : t(page.label),
          keywords: [page.path],
          to: page.path,
        }))
      : []

    // Settings answer a typed word, not an empty box: forty of them listed
    // before anything is typed would push the services off the screen.
    const settings: PaletteItem[] = settingEntries(can).map((entry) => ({
      id: entry.id,
      group: 'settings',
      label: `${t(entry.labelKey)} · ${t(entry.whereKey)}`,
      keywords: entry.keywords ?? [],
      to: entry.to,
    }))

    return [...recent, ...pages, ...serviceItems, ...settings, ...actions]
  }, [t, can, services.data, health.data, locale, locales, setLocale, open])

  const ranked = useMemo(() => rankPalette(query.trim() ? items : items.filter((item) => item.group !== 'settings'), query), [items, query])
  const sections = useMemo(() => groupPalette(ranked), [ranked])
  // The highlight indexes the flat ranking, so arrow keys cross group headings
  // instead of stopping at them.
  const flat = useMemo(() => sections.flatMap((section) => section.items), [sections])

  const close = useCallback(() => {
    setOpen(false)
    setQuery('')
    setHighlight(0)
  }, [])

  const run = useCallback(
    (index: number) => {
      const item = flat[index]
      if (!item) return
      close()
      if (item.action) item.action()
      // The query string travels with the navigation for the same reason the
      // sidebar carries it: the window and the environment are the question,
      // not the page.
      else if (item.to) navigate({ pathname: item.to, search })
    },
    [flat, navigate, search, close],
  )

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setOpen((was) => !was)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // Escape, the focus trap and giving the focus back are all here rather than
  // on the input's own onKeyDown, which handled only Escape and only while the
  // focus had not moved off the box.
  const dialogRef = useDialog<HTMLDivElement>({ open, onClose: close, initialFocus: inputRef })

  useEffect(() => setHighlight(0), [query])

  if (!open) return null

  return (
    <div className="palette-backdrop" onMouseDown={close}>
      <div
        ref={dialogRef}
        className="palette"
        role="dialog"
        aria-modal="true"
        aria-label={t('palette.title')}
        onMouseDown={(event) => event.stopPropagation()}
      >
        {/* A combobox, like ui/Select.tsx and for the same reason: the focus
            never leaves this box while the arrows walk the list, so the only
            way a reader is told what Enter will do is aria-activedescendant
            naming the row. Without it the arrows were silent. */}
        <input
          ref={inputRef}
          className="palette__input"
          role="combobox"
          value={query}
          placeholder={t('palette.placeholder')}
          aria-label={t('palette.title')}
          aria-expanded={flat.length > 0}
          aria-controls={flat.length > 0 ? listID : undefined}
          aria-activedescendant={flat[highlight] ? `${baseID}-o${highlight}` : undefined}
          aria-autocomplete="list"
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'ArrowDown') {
              event.preventDefault()
              setHighlight((current) => moveHighlight(current, 1, flat.length))
            } else if (event.key === 'ArrowUp') {
              event.preventDefault()
              setHighlight((current) => moveHighlight(current, -1, flat.length))
            } else if (event.key === 'Enter') {
              event.preventDefault()
              run(highlight)
            }
          }}
        />

        {flat.length === 0 ? (
          <p className="palette__empty">{t('palette.empty')}</p>
        ) : (
          /* The rows hung off the listbox through two unroled elements — a
             section <li> and a group <ul> — and a listbox whose children are
             not options or groups is not a listbox as far as ARIA is
             concerned. The layout needs both elements, so they are made
             transparent instead: presentation on the wrappers, a real group
             carrying the section's name, and the visible heading hidden from
             the reader because the group already says it. */
          <ul className="palette__list" id={listID} role="listbox" aria-label={t('palette.title')}>
            {sections.map((section) => {
              const title = t(`palette.section.${section.group}`)
              return (
                <li key={section.group} className="palette__section" role="presentation">
                  <p className="palette__section-title" aria-hidden="true">
                    {title}
                  </p>
                  <ul className="palette__group" role="group" aria-label={title}>
                    {section.items.map((item) => {
                      const index = flat.indexOf(item)
                      return (
                        <li key={item.id} role="presentation">
                          <button
                            type="button"
                            id={`${baseID}-o${index}`}
                            role="option"
                            aria-selected={index === highlight}
                            className={
                              index === highlight ? 'palette__item palette__item--on' : 'palette__item'
                            }
                            onMouseEnter={() => setHighlight(index)}
                            onClick={() => run(index)}
                          >
                            {item.label}
                          </button>
                        </li>
                      )
                    })}
                  </ul>
                </li>
              )
            })}
          </ul>
        )}
      </div>
    </div>
  )
}
