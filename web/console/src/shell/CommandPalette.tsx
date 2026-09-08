import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { LOCALE_NAMES } from '../i18n/i18n'
import { groupPalette, moveHighlight, rankPalette } from './palette'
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

  const items = useMemo<PaletteItem[]>(() => {
    const pillars = health.data?.pillars
    const pages: PaletteItem[] = [
      { id: 'page:/', group: 'pages', label: t('nav.services'), to: '/', keywords: ['/'] },
      { id: 'page:/map', group: 'pages', label: t('nav.map'), to: '/map', keywords: ['/map', 'topology'] },
      { id: 'page:/traces', group: 'pages', label: t('nav.traces'), to: '/traces', keywords: ['/traces'] },
      ...(!pillars || pillars.logs
        ? [{ id: 'page:/logs', group: 'pages' as const, label: t('nav.logs'), to: '/logs', keywords: ['/logs'] }]
        : []),
      ...(!pillars || pillars.metrics
        ? [{ id: 'page:/metrics', group: 'pages' as const, label: t('nav.metrics'), to: '/metrics', keywords: ['/metrics'] }]
        : []),
      ...(!pillars || pillars.profiles
        ? [{ id: 'page:/profiles', group: 'pages' as const, label: t('nav.profiles'), to: '/profiles', keywords: ['/profiles'] }]
        : []),
      { id: 'page:/changes', group: 'pages', label: t('nav.changes'), to: '/changes' },
      ...(can('alerts:read')
        ? [{ id: 'page:/alerts', group: 'pages' as const, label: t('nav.alerts'), to: '/alerts' }]
        : []),
      ...(can('incidents:read')
        ? [{ id: 'page:/incidents', group: 'pages' as const, label: t('nav.incidents'), to: '/incidents' }]
        : []),
      ...(can('slo:read') ? [{ id: 'page:/slos', group: 'pages' as const, label: t('nav.slos'), to: '/slos' }] : []),
      {
        id: 'page:/dashboards',
        group: 'pages',
        label: t('nav.dashboards'),
        to: '/dashboards',
        keywords: ['/dashboards'],
      },
      { id: 'page:/setup', group: 'pages', label: t('nav.setup'), to: '/setup' },
      { id: 'page:/glossary', group: 'pages', label: t('glossary.title'), to: '/glossary' },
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

    return [...pages, ...serviceItems, ...actions]
  }, [t, can, services.data, health.data, locale, locales, setLocale])

  const ranked = useMemo(() => rankPalette(items, query), [items, query])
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

  useEffect(() => {
    if (open) inputRef.current?.focus()
  }, [open])

  useEffect(() => setHighlight(0), [query])

  if (!open) return null

  return (
    <div className="palette-backdrop" onMouseDown={close}>
      <div
        className="palette"
        role="dialog"
        aria-modal="true"
        aria-label={t('palette.title')}
        onMouseDown={(event) => event.stopPropagation()}
      >
        <input
          ref={inputRef}
          className="palette__input"
          value={query}
          placeholder={t('palette.placeholder')}
          aria-label={t('palette.title')}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Escape') close()
            else if (event.key === 'ArrowDown') {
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
          <ul className="palette__list" role="listbox" aria-label={t('palette.title')}>
            {sections.map((section) => (
              <li key={section.group} className="palette__section">
                <p className="palette__section-title">{t(`palette.section.${section.group}`)}</p>
                <ul className="palette__group">
                  {section.items.map((item) => {
                    const index = flat.indexOf(item)
                    return (
                      <li key={item.id}>
                        <button
                          type="button"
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
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}
