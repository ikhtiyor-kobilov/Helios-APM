import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useLocation } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import { ApiError, getPreferences } from '../lib/api'
import type { SavedSearch } from '../lib/api'
import { copyText } from '../lib/clipboard'
import { patchPreferences, rememberedPreferences } from '../lib/preferences'
import { savedHref, savedQuery, withSaved } from '../lib/savedSearch'
import { useToast } from '../ui/Toast'

import './savedSearches.css'

/*
 * "Saved searches" on the logs and traces pages: the filters on screen kept
 * under a name, on the account (preferences.saved_searches) so they follow
 * the person to another browser. Opening one is a plain link, so it opens in
 * a new tab like any other; "copy link" puts the same address on the
 * clipboard for a colleague, who sees the same filters on their own window.
 *
 * A disclosure rather than a menu: it holds a list, a form and two buttons a
 * row, and a <details> gives the open state, Esc-free closing and the
 * keyboard for nothing.
 */
export function SavedSearches({ path }: { path: SavedSearch['path'] }) {
  const { t } = useI18n()
  const toast = useToast()
  const { search } = useLocation()
  const [list, setList] = useState<SavedSearch[]>(() => rememberedPreferences().saved_searches ?? [])
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)

  // The tab's copy may predate a search saved in another tab.
  useEffect(() => {
    const controller = new AbortController()
    getPreferences(controller.signal)
      .then((prefs) => setList(prefs.saved_searches ?? []))
      .catch(() => {})
    return () => controller.abort()
  }, [])

  const mine = list.filter((entry) => entry.path === path)
  const query = savedQuery(search)

  async function write(next: (fresh: SavedSearch[]) => SavedSearch[]) {
    // Read again before writing: another tab may have saved one meanwhile.
    const fresh = await getPreferences()
    const saved = await patchPreferences({ saved_searches: next(fresh.saved_searches ?? []) })
    setList(saved.saved_searches ?? [])
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    const entry: SavedSearch = { name: name.trim(), path, query }
    if (!entry.name) return
    setBusy(true)
    try {
      await write((fresh) => withSaved(fresh, entry))
      setName('')
      toast.ok(t('saved.done', { name: entry.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('saved.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(entry: SavedSearch) {
    const same = (s: SavedSearch) => s.path === entry.path && s.name === entry.name
    try {
      await write((fresh) => fresh.filter((s) => !same(s)))
      toast.ok(t('saved.removed', { name: entry.name }), {
        label: t('common.undo'),
        run: () => void write((fresh) => withSaved(fresh, entry)).catch(() => toast.error(t('saved.failed'))),
      })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('saved.failed'))
    }
  }

  async function copy(entry: SavedSearch) {
    if (await copyText(new URL(savedHref(entry), window.location.origin).href)) toast.ok(t('saved.copied', { name: entry.name }))
    else toast.error(t('share.failed'))
  }

  return (
    <details className="saved-searches">
      <summary className="button">{t('saved.title', { count: mine.length })}</summary>
      <div className="saved-menu">
        {mine.length === 0 ? (
          <p className="admin-note">{t('saved.none')}</p>
        ) : (
          <ul className="saved-list">
            {mine.map((entry) => (
              <li key={entry.name}>
                <Link to={savedHref(entry)} className="saved-name" aria-current={entry.query === query ? 'true' : undefined}>
                  {entry.name}
                </Link>
                <button type="button" className="button" onClick={() => void copy(entry)} aria-label={t('saved.copy', { name: entry.name })} title={t('saved.copy', { name: entry.name })}>
                  {t('saved.copy.short')}
                </button>
                <button type="button" className="button" onClick={() => void remove(entry)} aria-label={t('saved.remove', { name: entry.name })} title={t('saved.remove', { name: entry.name })}>
                  ×
                </button>
              </li>
            ))}
          </ul>
        )}
        <form className="saved-form" onSubmit={(event) => void save(event)}>
          <label className="field field-stacked">
            <span className="field-label">{t('saved.name')}</span>
            <input required maxLength={80} value={name} onChange={(event) => setName(event.target.value)} />
          </label>
          <button type="submit" className="button button-primary" disabled={busy || !name.trim()}>
            {t('saved.save')}
          </button>
        </form>
      </div>
    </details>
  )
}
