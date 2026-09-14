import { useCallback, useEffect, useId, useRef, useState } from 'react'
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
  /** The view a DELETE is in flight for. A second click on the same row would
   *  be a second request against an id the first one is already removing. */
  const [removing, setRemoving] = useState<number | null>(null)

  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const panelID = useId()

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

  /*
   * A panel over the page has to close the way every other one does.
   *
   * It sits above the content, so the ways out an operator reaches for are a
   * click somewhere else and Escape — Escape is handled on the panel itself,
   * where the focus already is. Leaving by Tab counts too: a popup behind a
   * focus that has walked out of it is a menu nobody can see they left open.
   *
   * Listeners are registered only while it is open, so the closed control
   * costs the page nothing.
   */
  useEffect(() => {
    if (!open) return

    const onPointerDown = (event: PointerEvent) => {
      if (rootRef.current?.contains(event.target as Node)) return
      setOpen(false)
    }
    const onFocusIn = (event: FocusEvent) => {
      // A delete takes its own row away and the focus with it, which lands on
      // the body: that is the panel losing its focus, not the operator leaving
      // it, and closing there would shut the panel under their hands.
      const next = event.target as Node | null
      if (!next || rootRef.current?.contains(next)) return
      setOpen(false)
    }

    document.addEventListener('pointerdown', onPointerDown, true)
    document.addEventListener('focusin', onFocusIn)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      document.removeEventListener('focusin', onFocusIn)
    }
  }, [open])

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
    setRemoving(view.id)
    try {
      await deleteSavedView(view.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The view could not be removed.')
    } finally {
      setRemoving(null)
    }
  }

  function close(restoreFocus: boolean) {
    setOpen(false)
    // Escape and a pick both leave the focus where the panel used to be, which
    // is nowhere. It goes back to the control that opened it.
    if (restoreFocus) triggerRef.current?.focus()
  }

  return (
    <div
      className="views"
      ref={rootRef}
      onKeyDown={(event) => {
        if (event.key !== 'Escape' || !open) return
        event.stopPropagation()
        close(true)
      }}
    >
      <button
        type="button"
        className="button"
        ref={triggerRef}
        aria-expanded={open}
        aria-controls={open ? panelID : undefined}
        onClick={() => setOpen((was) => !was)}
      >
        {t('views.title')}
        {views.length > 0 ? ` (${views.length})` : ''}
      </button>

      {/* A group rather than a dialog: it is a panel attached to its button, it
          does not take the page over, and a dialog role promises a focus trap
          and a modal backdrop that this neither has nor wants. */}
      {open && (
        <div className="views__panel" id={panelID} role="group" aria-label={t('views.title')}>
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
                  {/* Named after the view it removes: a column of buttons all
                      called "Delete" is a column of identical controls to
                      anybody who cannot see the row each one sits in. */}
                  <button
                    type="button"
                    className="views__delete"
                    aria-label={t('views.delete.named', { name: view.name })}
                    disabled={removing !== null}
                    onClick={() => void remove(view)}
                  >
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
