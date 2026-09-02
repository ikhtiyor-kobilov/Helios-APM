import { Navigate, Route, Routes } from 'react-router'

import { AppShell } from './shell/AppShell'
import { QueryProvider } from './state/query'
import { AuthProvider } from './auth/AuthProvider'
import { RequireAuth } from './auth/guards'
import { Login } from './routes/Login'
import { Overview } from './routes/Overview'
import { ServiceMap } from './routes/ServiceMap'
import { Traces } from './routes/Traces'
import { Changes } from './routes/Changes'
import { TraceDetail } from './routes/TraceDetail'
import { ServiceDetail } from './routes/ServiceDetail'
import { Users } from './routes/admin/Users'
import { NotFound } from './routes/NotFound'

export function App() {
  return (
    <AuthProvider>
      <Routes>
        {/* Outside the shell, and outside QueryProvider: the shell polls the
            API on a timer, and doing that behind a login screen would be a
            wall of 401s nobody asked for. */}
        <Route path="/login" element={<Login />} />

        <Route
          element={
            <RequireAuth>
              <QueryProvider>
                <AppShell />
              </QueryProvider>
            </RequireAuth>
          }
        >
          <Route index element={<Overview />} />
          <Route path="map" element={<ServiceMap />} />
          <Route path="traces" element={<Traces />} />
          <Route path="changes" element={<Changes />} />
          <Route path="traces/:traceId" element={<TraceDetail />} />
          {/* The list of services is the index; a named one is its own page. */}
          <Route path="services" element={<Navigate to="/" replace />} />
          <Route path="services/:name" element={<ServiceDetail />} />
          <Route path="admin/users" element={<Users />} />
          <Route path="*" element={<NotFound />} />
        </Route>
      </Routes>
    </AuthProvider>
  )
}
