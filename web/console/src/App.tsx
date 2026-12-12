import { lazy, Suspense } from 'react'
import { Route, Routes } from 'react-router'

import { AppShell } from './shell/AppShell'
import { QueryProvider } from './state/query'
import { AuthProvider } from './auth/AuthProvider'
import { I18nProvider } from './i18n/I18nProvider'
import { RequireAuth } from './auth/guards'
import { ToastProvider } from './ui/Toast'
import { ConfirmProvider } from './ui/Confirm'
import { Login } from './routes/Login'
import { pageRoutes } from './pageRoutes'
import { WatchlistProvider } from './watchlist/WatchlistProvider'


const TvMode = lazy(() => import('./tv/TvMode').then((m) => ({ default: m.TvMode })))
const AcceptInvitation = lazy(() => import('./routes/AcceptInvitation').then((m) => ({ default: m.AcceptInvitation })))

export function App() {
  return (
    <I18nProvider>
      {/* Both of these wrap the router rather than sitting inside the shell:
          the login and invitation screens are outside it, and a refused
          sign-in is exactly the kind of thing that has to be able to say so. */}
      <ToastProvider>
        <ConfirmProvider>
          <AuthProvider>
            <Routes>
            {/* Outside the shell, and outside QueryProvider: the shell polls the
                API on a timer, and doing that behind a login screen would be a
                wall of 401s nobody asked for. */}
            <Route path="/login" element={<Login />} />
            {/* Also outside the shell, and for a stronger reason: the visitor has
                no account yet, so a guard here would be a loop with no exit. */}
            {/* Its own boundary: it is outside the shell, so there is no
                Suspense above it to catch the lazy import. */}
            <Route
              path="/invitations/:token"
              element={
                <Suspense fallback={null}>
                  <AcceptInvitation />
                </Suspense>
              }
            />

            {/* The wall display: signed in and live like the shell, but without
                it — no rail, no header, nothing a room across the office would
                read as clutter. */}
            <Route
              path="/tv"
              element={
                <RequireAuth>
                  <QueryProvider>
                    <WatchlistProvider>
                      <Suspense fallback={null}>
                        <TvMode />
                      </Suspense>
                    </WatchlistProvider>
                  </QueryProvider>
                </RequireAuth>
              }
            />

            <Route
              element={
                <RequireAuth>
                  <QueryProvider>
                    <AppShell />
                  </QueryProvider>
                </RequireAuth>
              }
            >
              {pageRoutes}
            </Route>
            </Routes>
          </AuthProvider>
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  )
}
