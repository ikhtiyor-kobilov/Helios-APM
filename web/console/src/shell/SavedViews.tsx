import { useCallback, useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { ApiError, deleteSavedView, getSavedViews, saveView } from '../lib/api'
import type { SavedView } from '../lib/api'
import { useI18n } from '../i18n/I18nProvider'
import './views.css'

/*
 * Saved views.
 *
 * The console already treats the query string as the question being asked —
 * the window, the environment, the service, the level — and the sidebar
 * carries it from page to page for that reason. A saved view is that question
 * written down and given a name.
 *
 * It is per route: a log filter offered on the trace page is noise, so the
 * control only lists what was saved from where you are standing, and hides
 * itself entirely on a page with nothing to filter.
 */

/** Pages where filters exist and are worth keeping. A view on the glossary or
 *  the admin screens would be a menu with nothing behind it. */
const ROUTES_WITH_FILTERS = ['/', '/traces', '/logs', '/metrics', '/profiles', '/incidents', '/alerts', '/slos']

export function SavedViews() {
  const { t } = useI18n()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()

  const [views, setViews] = useState<SavedView[]>([])
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [error, setError] = useState<string | null>(null)

  const offered = ROUTES_WITH_FILTERS.includes(pathname)

  const load = useCallback(async () => {
    if (!offered) return
    try {
      const response = await getSavedViews(pathname)
      setViews(response.views ?? [])
      setError(null)
    } catch (failure) {
      // A machine principal has no views and says so with a 400; that is not
      // an error worth a red line across the top bar.
      if (failure instanceof ApiError && (failure.status === 400 || failure.status === 404)) return
      setError(failure instanceof ApiError ? failure.message : 'Saved views could not be read.')
    }
  }, [offered, pathname])

  useEffect(() => {
    void load()
  }, [load])

  if (!offered) return null

  async function save() {
    const trimmed = name.trim()
    if (!trimmed) return
    try {
      await saveView({ name: trimmed, route: pathname, query: search.replace(/^\?/, '') })
      setName('')
      setOpen(false)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The view could not be saved.')
    }
  }

  async function remove(view: SavedView) {
    try {
      await deleteSavedView(view.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The view could not be removed.')
    }
  }

  return (
    <div className="views">
      <button
        type="button"
        className="button"
        aria-expanded={open}
        onClick={() => setOpen((was) => !was)}
      >
        {t('views.title')}
        {views.length > 0 ? ` (${views.length})` : ''}
      </button>

      {open && (
        <div className="views__panel" role="dialog" aria-label={t('views.title')}>
          {views.length === 0 ? (
            <p className="views__empty">{t('views.empty')}</p>
          ) : (
            <ul className="views__list">
              {views.map((view) => (
                <li key={view.id}>
                  <button
                    type="button"
                    className="views__apply"
                    onClick={() => {
                      setOpen(false)
                      // Applying a view is navigation, not state: the URL is
                      // the question, so a view that did not change it would
                      // be unshareable and would not survive a reload.
                      navigate({ pathname: view.route, search: view.query ? `?${view.query}` : '' })
                    }}
                  >
                    {view.name}
                  </button>
                  <button type="button" className="views__delete" onClick={() => void remove(view)}>
                    {t('views.delete')}
                  </button>
                </li>
              ))}
            </ul>
          )}

          <div className="views__save">
            <label>
              <span className="views__label">{t('views.name')}</span>
              <input
                value={name}
                onChange={(event) => setName(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') void save()
                }}
              />
            </label>
            <button type="button" className="button button-primary" onClick={() => void save()}>
              {t('views.save')}
            </button>
          </div>

          {error && (
            <p className="views__error" role="alert">
              {error}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
