import { Suspense, useEffect, useRef } from 'react'
import { Outlet, useLocation } from 'react-router'

import { SkyField } from './SkyField'
import { CommandPalette } from './CommandPalette'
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
import { ErrorBoundary } from '../ui/ErrorBoundary'
import { Spinner } from '../ui/primitives'
import './shell.css'

export function AppShell() {
  const { pathname, search } = useLocation()
  const main = useRef<HTMLElement>(null)
  useSpotlight(main)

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
      <div className="shell">
        {/* The still gradient first, and the sky over it: the gradient is
            what is left wherever WebGL2 is not (SkyField removes itself). The
            sky is budgeted — a fixed pixel count, two dozen frames a second,
            stopped in a hidden tab — because a full-screen shader at the
            screen's resolution costs a core on a modest laptop. */}
        <div className="ambient" aria-hidden="true" />
        <SkyField />
        {/* First in the document, because that is the only place a skip link is
            any use. */}
        <SkipLink />
        {/* Mounted at the shell so Ctrl-K works on every page, including the
            ones that render their own full-screen views. */}
        <CommandPalette />
        {/* Shown once per browser, and never on the login screen: it is mounted
            inside the shell, which only renders for somebody already signed in. */}
        <Tour />
        <Header />
        <Sidebar />
        {/* tabIndex -1 so the skip link has something to move the focus to: a
            <main> is not focusable on its own. */}
        <main className="shell-main" id="content" tabIndex={-1} ref={main}>
          {/* Inside the scrolling column and sticky in it, so the content slides
              under the glass instead of stopping at a ruled edge. */}
          <TopBar />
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
                <Outlet />
              </div>
            </Suspense>
          </ErrorBoundary>
        </main>
      </div>
    </ThemeProvider>
  )
}
