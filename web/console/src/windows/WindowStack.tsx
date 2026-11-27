import { Suspense, createContext, useCallback, useContext, useEffect, useMemo, useRef } from 'react'
import type { ContextType, ReactNode } from 'react'
import { Link, Routes, UNSAFE_NavigationContext, UNSAFE_RouteContext, useLocation, useNavigate } from 'react-router'
import type { Path, To } from 'react-router'

import { pageRoutes } from '../pageRoutes'
import { crumbs } from '../shell/crumbs'
import { useT } from '../i18n/I18nProvider'
import { ErrorBoundary } from '../ui/ErrorBoundary'
import { Spinner } from '../ui/primitives'
import './windows.css'

/*
 * A window over the page, and a window over that.
 *
 * Working through a problem means opening one thing from another without losing
 * the place: the application, its errors, one error, the trace behind it. Each
 * of those as a page replaces the last, and each as a browser tab leaves a row
 * of tabs nobody can tell apart. So a page opened from inside a page arrives as
 * a large window over it, with its own title and its own way out.
 *
 * The stack is in the URL (`?w=/errors&w=/traces/ab12`): the back button closes
 * the top window, a reload brings them all back, and a link can be sent.
 *
 * A window holds the real page, not a copy. It renders the same routes with the
 * location overridden, so `useParams` and `useSearchParams` read the window's
 * own address, and it gives them a navigator of its own, so a link inside a window
 * opens the next window and a filter inside one changes that window.
 */

const PARAM = 'w'

/* What applies to every window rather than to one: the time range, the
   environment and the application are the console's, and a window reads them
   from the address of the page underneath it. */
const SHARED = ['app', 'env', 'range', 'from', 'to', 'refresh']

function ownSearch(search: string): string {
  const next = new URLSearchParams(search)
  next.delete(PARAM)
  for (const key of SHARED) next.delete(key)
  const out = next.toString()
  return out ? `?${out}` : ''
}

/** The address one window shows, with what is shared added back. */
export function windowLocation(entry: string, pageSearch: string): Pick<Path, 'pathname' | 'search'> {
  const at = entry.indexOf('?')
  const pathname = at < 0 ? entry : entry.slice(0, at)
  const merged = new URLSearchParams(at < 0 ? '' : entry.slice(at))
  const page = new URLSearchParams(pageSearch)
  for (const key of SHARED) {
    const value = page.get(key)
    if (value !== null && !merged.has(key)) merged.set(key, value)
  }
  const search = merged.toString()
  return { pathname, search: search ? `?${search}` : '' }
}

const TIME = ['range', 'from', 'to']

/**
 * The page's address with the time range a link or a zoom inside a window asked
 * for, or null when it asked for none other than the page's. The range is the
 * console's, so a window cannot keep one of its own; dropped instead, a card
 * opened at a failure's moment read the last minutes and said it was not there.
 */
export function pageTime(asked: string, pageSearch: string): URLSearchParams | null {
  const to = new URLSearchParams(asked)
  if (!to.has('range')) return null
  const page = new URLSearchParams(pageSearch)
  if (TIME.every((key) => to.get(key) === page.get(key))) return null
  for (const key of TIME) {
    const value = to.get(key)
    if (value === null) page.delete(key)
    else page.set(key, value)
  }
  return page
}

/** Parses what a navigator is handed, which may be a string or a partial path. */
export function toParts(to: To, current: Pick<Path, 'pathname'>): { pathname: string; search: string } {
  if (typeof to === 'string') {
    const url = new URL(to, `http://x${current.pathname}`)
    return { pathname: url.pathname, search: url.search }
  }
  return { pathname: to.pathname || current.pathname, search: to.search ?? '' }
}

/*
 * The pages worth a window. The rest are places rather than things: the
 * application list, the map, settings and the administration are somewhere you
 * go, and a window over them would have nothing to return to.
 */
const WINDOWED = [
  /^\/services\/[^/]+$/,
  /^\/problem$/,
  /^\/errors$/,
  /^\/transactions(\/view)?$/,
  /^\/tiers$/,
  /^\/backends$/,
  /^\/databases$/,
  /^\/performance$/,
  /^\/traces(\/.+)?$/,
  /^\/logs$/,
  /^\/metrics$/,
  /^\/changes$/,
  /^\/events$/,
  /^\/alerts$/,
  /^\/incidents(\/.+)?$/,
  /^\/infrastructure$/,
  /^\/resources$/,
]

export function opensInWindow(pathname: string): boolean {
  return WINDOWED.some((pattern) => pattern.test(pathname))
}

interface Windows {
  stack: string[]
  open: (to: { pathname: string; search: string }) => void
  /** Puts a new address in the window at this depth, in place. */
  replaceAt: (depth: number, to: { pathname: string; search: string }) => void
  close: () => void
}

const WindowsContext = createContext<Windows | null>(null)

function encodeEntry(to: { pathname: string; search: string }): string {
  return to.pathname + ownSearch(to.search)
}

export function WindowsProvider({ children }: { children: ReactNode }) {
  const { pathname, search } = useLocation()
  const navigate = useNavigate()
  const latest = useRef({ pathname, search })
  latest.current = { pathname, search }

  const stack = useMemo(() => new URLSearchParams(search).getAll(PARAM), [search])

  const write = useCallback(
    (entries: string[], replace: boolean, asked?: string) => {
      const next = (asked !== undefined && pageTime(asked, latest.current.search)) || new URLSearchParams(latest.current.search)
      next.delete(PARAM)
      for (const entry of entries) next.append(PARAM, entry)
      const out = next.toString()
      navigate({ pathname: latest.current.pathname, search: out ? `?${out}` : '' }, { replace })
    },
    [navigate],
  )

  const current = useCallback(() => new URLSearchParams(latest.current.search).getAll(PARAM), [])

  const value = useMemo<Windows>(
    () => ({
      stack,
      open: (to) => write([...current(), encodeEntry(to)], false, to.search),
      replaceAt: (depth, to) => {
        const entries = current()
        entries[depth] = encodeEntry(to)
        write(entries, true, to.search)
      },
      // Through the history when it can be, so forward works as it does
      // everywhere else; a window opened by a pasted link has nothing behind it.
      close: () => write(current().slice(0, -1), false),
    }),
    [stack, write, current],
  )

  return <WindowsContext.Provider value={value}>{children}</WindowsContext.Provider>
}

function useWindows(): Windows {
  const windows = useContext(WindowsContext)
  if (!windows) throw new Error('useWindows is used outside WindowsProvider')
  return windows
}

type Navigation = NonNullable<ContextType<typeof UNSAFE_NavigationContext>>

/**
 * Gives the page underneath, and the rail while an application is open, a
 * navigator that opens windows: the pages keep their plain links.
 */
export function OpensWindows({ children, enabled = true }: { children: ReactNode; enabled?: boolean }) {
  const base = useContext(UNSAFE_NavigationContext)
  const { pathname } = useLocation()
  const { open } = useWindows()

  const value = useMemo<Navigation>(() => {
    const navigator = Object.create(base.navigator) as Navigation['navigator']
    navigator.push = (to, state, options) => {
      const parts = toParts(to, { pathname })
      if (parts.pathname !== pathname && opensInWindow(parts.pathname)) open(parts)
      else base.navigator.push(to, state, options)
    }
    return { ...base, navigator }
  }, [base, open, pathname])

  if (!enabled) return <>{children}</>
  return <UNSAFE_NavigationContext.Provider value={value}>{children}</UNSAFE_NavigationContext.Provider>
}

/** The page inside one window: the same routes, at the window's own address. */
function WindowPage({ depth, entry }: { depth: number; entry: string }) {
  const base = useContext(UNSAFE_NavigationContext)
  const { search } = useLocation()
  const { open, replaceAt, close } = useWindows()
  const location = useMemo(() => windowLocation(entry, search), [entry, search])

  const navigation = useMemo<Navigation>(() => {
    const navigator = Object.create(base.navigator) as Navigation['navigator']
    navigator.push = (to) => {
      const parts = toParts(to, location)
      // A filter changes this window. Anything else is the next one.
      if (parts.pathname === location.pathname) replaceAt(depth, parts)
      else if (opensInWindow(parts.pathname)) open(parts)
      else base.navigator.push(to)
    }
    navigator.replace = (to) => replaceAt(depth, toParts(to, location))
    navigator.go = (delta) => {
      if (delta < 0) close()
    }
    return { ...base, navigator }
  }, [base, close, depth, location, open, replaceAt])

  return (
    <UNSAFE_NavigationContext.Provider value={navigation}>
      {/* Nothing above a window is its parent: the routes match from the top. */}
      <UNSAFE_RouteContext.Provider value={{ outlet: null, matches: [], isDataRoute: false }}>
        <Routes location={location}>{pageRoutes}</Routes>
      </UNSAFE_RouteContext.Provider>
    </UNSAFE_NavigationContext.Provider>
  )
}

function WindowFrame({ entry, depth, top, onClose }: { entry: string; depth: number; top: boolean; onClose: () => void }) {
  const t = useT()
  const { search } = useLocation()
  const location = windowLocation(entry, search)
  const crumb = crumbs(location.pathname, location.search).at(-1)
  const title = crumb ? (crumb.literal ? crumb.label : t(crumb.label)) : 'HELIOS'
  const panel = useRef<HTMLElement>(null)

  useEffect(() => {
    if (top) panel.current?.focus({ preventScroll: true })
  }, [top])

  return (
    <div className="win-layer" style={{ zIndex: `calc(var(--z-window) + ${depth})` }}>
      <div className="win-scrim" aria-hidden="true" onClick={top ? onClose : undefined} />
      <section
        ref={panel}
        className="win"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        inert={!top}
        style={{ '--win-depth': depth } as React.CSSProperties}
      >
        <header className="win-bar">
          <h2 className="win-title">{title}</h2>
          <Link className="win-action" to={{ ...location }} reloadDocument title={t('window.fullPage')}>
            {t('window.fullPage')}
          </Link>
          <button type="button" className="win-close" onClick={onClose} aria-label={t('window.close')} title={t('window.close')}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M3.5 3.5l9 9M12.5 3.5l-9 9" />
            </svg>
          </button>
        </header>
        <div className="win-body">
          <ErrorBoundary resetKey={entry}>
            <Suspense fallback={<Spinner />}>
              <div className="page-enter" key={location.pathname}>
                <WindowPage depth={depth} entry={entry} />
              </div>
            </Suspense>
          </ErrorBoundary>
        </div>
      </section>
    </div>
  )
}

/** The open windows, drawn over the shell. */
export function WindowLayer() {
  const { stack, close } = useWindows()
  const open = stack.length > 0

  useEffect(() => {
    if (!open) return
    const shell = document.querySelector<HTMLElement>('.shell-under-windows')
    if (shell) shell.inert = true
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return
      // A confirmation or a popover inside the window closes first.
      if (document.querySelector('[role="alertdialog"], [data-popover-open="true"]')) return
      close()
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      if (shell) shell.inert = false
    }
  }, [open, close])

  if (!open) return null
  return (
    <>
      {stack.map((entry, depth) => (
        <WindowFrame key={`${depth}:${entry.split('?')[0]}`} entry={entry} depth={depth} top={depth === stack.length - 1} onClose={close} />
      ))}
    </>
  )
}
