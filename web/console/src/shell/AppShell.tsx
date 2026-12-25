import { Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { Outlet, useLocation } from 'react-router'

import { ApplyPreferences } from './ApplyPreferences'
import { CommandPalette } from './CommandPalette'
import { Shortcuts } from './Shortcuts'
import { Sidebar } from './Sidebar'
import { Tour } from './Tour'
import { SkipLink } from './SkipLink'
import { ThemeProvider } from './ThemeProvider'
import { TopBar } from './TopBar'
import { Header } from './Header'
import { Breadcrumbs } from './Breadcrumbs'
import { crumbs } from './crumbs'
import { rememberRecent } from './recent'
import { useSpotlight } from './useSpotlight'
import { useTabStatus } from './useTabStatus'
import { useUnsavedGuard } from './useUnsavedGuard'
import { useRouteFocus } from './useRouteFocus'
import { ConnectionBanner } from './ConnectionBanner'
import { FirstPasswordBanner } from './FirstPasswordBanner'
import { useFieldValidity } from './useFieldValidity'
import { WhatsNewCard } from '../whatsnew/WhatsNewCard'
import { WhatsNewProvider } from '../whatsnew/WhatsNewProvider'
import { WatchlistProvider } from '../watchlist/WatchlistProvider'
import { OpensWindows, WindowLayer, WindowsProvider } from '../windows/WindowStack'
import { useQueryState } from '../state/query'
import { ErrorBoundary } from '../ui/ErrorBoundary'
import { Spinner } from '../ui/primitives'
import './shell.css'

/** The console's own pages: nothing on them is read over a time window, in an
 *  environment or for an application, so the controls that set those would
 *  only look as if they did something. */
const NO_WINDOW = ['/admin', '/setup', '/guide', '/glossary', '/whats-new', '/account']

export function usesWindow(pathname: string): boolean {
  return !NO_WINDOW.some((to) => pathname === to || pathname.startsWith(`${to}/`))
}

export function AppShell() {
  const { pathname, search } = useLocation()
  const main = useRef<HTMLElement>(null)
  const { app } = useQueryState()
  useSpotlight(main)
  const incidents = useTabStatus()
  useUnsavedGuard()
  useRouteFocus(main)
  useFieldValidity()

  // On a phone the rail is a drawer. It is open on the page it was opened
  // on, so following one of its links closes it without an effect to say so.
  const [menuAt, setMenuAt] = useState<string | null>(null)
  const menu = menuAt === pathname
  const closeMenu = useCallback(() => setMenuAt(null), [])

  // Each page opened goes to the palette's recent list, named by the last
  // crumb of its trail; a page with no trail is not one worth going back to.
  useEffect(() => {
    const here = crumbs(pathname, search).at(-1)
    if (here) rememberRecent({ path: pathname, label: here.label, literal: Boolean(here.literal) })
    // The search is read, not followed: a filter typed on a page is not a
    // new page to remember.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname])

  return (
    <ThemeProvider>
      <ApplyPreferences />
      <WhatsNewProvider>
      <WatchlistProvider>
      <WindowsProvider>
      <div className="shell-under-windows">
      <div className="shell">
        {/* A still backdrop, not a sky. The animated one behind every page
            was a starfield showing through tables, where a star reads as a
            speck of dirt on a number; the sky stays on the sign-in page, the
            one screen that is a first impression rather than a workplace. */}
        <div className="ambient" aria-hidden="true" />
        {/* First in the document, because that is the only place a skip link is
            any use. */}
        <SkipLink />
        {/* Mounted at the shell so Ctrl-K works on every page, including the
            ones that render their own full-screen views. */}
        <CommandPalette />
        <Shortcuts />
        {/* Shown once per browser, and never on the login screen: it is mounted
            inside the shell, which only renders for somebody already signed in. */}
        <Tour />
        <WhatsNewCard />
        {/* The window, environment and application pickers ride in the header
            rather than in a bar of their own under it: one row instead of two,
            which on a laptop's 700-pixel-tall window is a table row more. */}
        <Header menuOpen={menu} onMenu={() => setMenuAt(menu ? null : pathname)}>
          {usesWindow(pathname) && <TopBar />}
        </Header>
        {/* With an application open the rail is its parts: each one is opened
            over it, not instead of it. */}
        <OpensWindows enabled={Boolean(app)}>
          <Sidebar open={menu} onClose={closeMenu} incidents={incidents} />
        </OpensWindows>
        {menu && <div className="rail-scrim" aria-hidden="true" onClick={closeMenu} />}
        {/* tabIndex -1 so the skip link has something to move the focus to: a
            <main> is not focusable on its own. */}
        <main className="shell-main" id="content" tabIndex={-1} ref={main}>
          <ConnectionBanner />
          <FirstPasswordBanner />
          <Breadcrumbs />
          {/* Around the routed page rather than around the shell: a page that
              throws must leave the rail and the top bar standing, so the way out
              of a broken view is a click rather than a reload. The pathname
              resets it, because a boundary that stays caught across a navigation
              would blank every page after the first one. */}
          <ErrorBoundary resetKey={pathname}>
            {/* Inside the shell, not around it: every page but the first is a
                lazy import now, and a fallback that replaced the rail and the
                top bar would make each first visit to a page look like a reload.
                The spinner is the one a slow page already shows while it fetches
                its data, so a slow network and a slow query look the same — which
                they are, to the person waiting. */}
            <Suspense fallback={<Spinner />}>
              {/* Keyed by the path, so each page arrives with its own entrance
                  rather than a refresh of the old one replaying it. */}
              <div className="page-enter" key={pathname}>
                <OpensWindows>
                  <Outlet />
                </OpensWindows>
              </div>
            </Suspense>
          </ErrorBoundary>
        </main>
      </div>
      </div>
      <WindowLayer />
      </WindowsProvider>
      </WatchlistProvider>
      </WhatsNewProvider>
    </ThemeProvider>
  )
}
