import { useEffect, useId, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import { LOCALE_NAMES } from '../i18n/i18n'
import type { Locale } from '../i18n/i18n'
import { Select } from '../ui/Select'
import type { Principal } from '../lib/api'
import { useTheme } from './ThemeProvider'
import { THEME_CHOICES } from './skyclock'
import type { ThemeChoice } from './skyclock'
import './account.css'

/*
 * Who you are, how the console reads, and what it is running.
 *
 * The top bar had thirteen things in it, and at 1440 the refresh button was
 * already wrapping onto a second line. Five of the thirteen were not about
 * what is on the screen: the language, the version, the email, the role and
 * the way out. None of those change during an incident, and four of them are
 * read once a day at most.
 *
 * So they sit behind one control at the end of the bar, which leaves the row
 * holding only the things that answer "what am I looking at" — the window, the
 * environment, the refresh, and whether the numbers are still arriving.
 *
 * The language stays with them rather than moving to a settings page, because
 * it belongs to the person at the screen and not to their account: somebody
 * who reads Russian at their desk and English on the response laptop should
 * not have to save a profile to do it.
 */

export function AccountMenu({
  principal,
  version,
  onSignOut,
}: {
  principal: Principal | null
  version?: string
  onSignOut: () => void
}) {
  const { t, locale, setLocale, locales } = useI18n()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuID = useId()
  const localeLabelID = `${menuID}-locale`
  const themeLabelID = `${menuID}-theme`
  const sky = useTheme()
  const { search } = useLocation()

  const signedIn = principal !== null && principal.auth_enabled
  const user = principal?.user
  const name = signedIn ? user?.display_name || user?.email || '' : ''

  /*
   * The ways out of a panel over the page: a click somewhere else, Escape, and
   * the focus walking out of it. All registered only while it is open, so the
   * closed control costs the page nothing — and Escape gives the trigger the
   * focus back, because a keyboard left at the top of the document is several
   * Tabs from where it was working.
   *
   * "Somewhere else" has to know about the language dropdown. Its list is
   * rendered into the body, not into this panel (see ui/Select.tsx), so a
   * pick from it looked like a click outside: the panel closed under the
   * pointer on every language change. And Escape is listened for after the
   * page rather than before it, so an open dropdown closes itself first — it
   * marks the key as handled — and the panel only on the next press.
   */
  useEffect(() => {
    if (!open) return

    const inside = (target: EventTarget | null) =>
      target instanceof Node &&
      (rootRef.current?.contains(target) ||
        (target instanceof Element && target.closest('[role="listbox"]') !== null))

    const onPointerDown = (event: PointerEvent) => {
      if (inside(event.target)) return
      setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return
      event.preventDefault()
      setOpen(false)
      triggerRef.current?.focus()
    }
    const onFocusIn = (event: FocusEvent) => {
      if (inside(event.target)) return
      setOpen(false)
    }

    document.addEventListener('pointerdown', onPointerDown, true)
    document.addEventListener('keydown', onKey)
    document.addEventListener('focusin', onFocusIn)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      document.removeEventListener('keydown', onKey)
      document.removeEventListener('focusin', onFocusIn)
    }
  }, [open])

  return (
    <div className="account" ref={rootRef}>
      <button
        ref={triggerRef}
        type="button"
        className="account-trigger"
        aria-expanded={open}
        aria-controls={open ? menuID : undefined}
        aria-label={signedIn ? undefined : t('account.menu')}
        onClick={() => setOpen((was) => !was)}
      >
        {/* A monogram rather than an icon: at a glance it is the difference
            between the two accounts an operator switches between, which a
            generic person-shape never is. */}
        <span className="account-mark" aria-hidden="true">
          {monogram(name)}
        </span>
        {name && <span className="account-name">{name}</span>}
        <svg className="account-caret" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M2.5 4.5L6 8l3.5-3.5" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      </button>

      {open && (
        /* A group, not a menu. role="menu" promises a list of menuitems moved
           through with the arrow keys, and this holds an email, a dropdown and
           a build number: a screen reader in menu mode skipped straight past
           the language control. */
        <div className="account-panel" id={menuID} role="group" aria-label={t('account.menu')}>
          {signedIn && user && (
            <div className="account-identity">
              <p className="account-email" title={user.email}>
                {user.email}
              </p>
              {user.role && <span className="role-badge">{t(`role.${user.role}`)}</span>}
            </div>
          )}

          <div className="account-row">
            <span className="account-row-label" id={localeLabelID}>
              {t('shell.language')}
            </span>
            <Select
              label={t('shell.language')}
              labelledBy={localeLabelID}
              value={locale}
              onChange={(next) => setLocale(next as Locale)}
              options={locales.map((code) => ({ value: code, label: LOCALE_NAMES[code] }))}
            />
          </div>

          {sky.available && (
            /* Beside the language, for the same reason: it is how this
               reader's room is lit, not a property of their account. */
            <div className="account-row">
              <span className="account-row-label" id={themeLabelID}>
                {t('shell.theme')}
              </span>
              <Select
                label={t('shell.theme')}
                labelledBy={themeLabelID}
                value={sky.choice}
                onChange={(next) => sky.setChoice(next as ThemeChoice)}
                options={THEME_CHOICES.map((choice) => ({ value: choice, label: t(`shell.theme.${choice}`) }))}
              />
            </div>
          )}

          {/* Opened once, onto the office TV: not worth a place in the bar
              every page carries. It keeps the window and environment in view. */}
          <Link className="account-link" to={{ pathname: '/tv', search }} title={t('tv.open.hint')} onClick={() => setOpen(false)}>
            {t('tv.title')}
          </Link>

          {version && (
            /* The same two-column row as the language above it: a label and
               its value, rather than two words run together into "Build dev". */
            <p className="account-row account-version">
              <span className="account-row-label">{t('account.build')}</span>
              <span className="num">{version}</span>
            </p>
          )}

          {signedIn && user?.kind === 'user' && (
            /* A link rather than a button: the password and the sessions are
               a page, and a page is something you can open in a new tab. */
            <Link className="account-link" to="/account" onClick={() => setOpen(false)}>
              {t('account.security')}
            </Link>
          )}

          {signedIn && (
            <button type="button" className="button account-signout" onClick={onSignOut}>
              {t('shell.signOut')}
            </button>
          )}
        </div>
      )}
    </div>
  )
}

/** One or two letters from whatever the account is called. `?` when it is
 *  called nothing, which is what an instance with authentication off looks
 *  like. */
function monogram(name: string): string {
  const words = name.split(/[\s@._-]+/).filter(Boolean)
  if (words.length === 0) return '?'
  if (words.length === 1) return words[0].slice(0, 2).toUpperCase()
  return (words[0][0] + words[1][0]).toUpperCase()
}
