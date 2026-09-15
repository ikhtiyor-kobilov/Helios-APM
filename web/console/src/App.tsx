import { Navigate, Route, Routes } from 'react-router'

import { AppShell } from './shell/AppShell'
import { QueryProvider } from './state/query'
import { AuthProvider } from './auth/AuthProvider'
import { I18nProvider } from './i18n/I18nProvider'
import { RequireAuth } from './auth/guards'
import { ToastProvider } from './ui/Toast'
import { ConfirmProvider } from './ui/Confirm'
import { Login } from './routes/Login'
import { Overview } from './routes/Overview'
import { ServiceMap } from './routes/ServiceMap'
import { Traces } from './routes/Traces'
import { Logs } from './routes/Logs'
import { Metrics } from './routes/Metrics'
import { Profiles } from './routes/Profiles'
import { Changes } from './routes/Changes'
import { Alerts } from './routes/Alerts'
import { SLOs } from './routes/SLOs'
import { Incidents } from './routes/Incidents'
import { IncidentDetail } from './routes/IncidentDetail'
import { TraceDetail } from './routes/TraceDetail'
import { ServiceDetail } from './routes/ServiceDetail'
import { Setup } from './routes/Setup'
import { Dashboards } from './dashboard/Dashboards'
import { DashboardView } from './dashboard/DashboardView'
import { DashboardEditor } from './dashboard/DashboardEditor'
import { Guide } from './routes/Guide'
import { Glossary } from './routes/Glossary'
import { AcceptInvitation } from './routes/AcceptInvitation'
import { AdminLayout } from './routes/admin/AdminLayout'
import { Users } from './routes/admin/Users'
import { Invitations } from './routes/admin/Invitations'
import { Teams } from './routes/admin/Teams'
import { ApiKeys } from './routes/admin/ApiKeys'
import { Registry } from './routes/admin/Registry'
import { Repositories } from './routes/admin/Repositories'
import { Settings } from './routes/admin/Settings'
import { Audit } from './routes/admin/Audit'
import { AlertRules } from './routes/admin/AlertRules'
import { Channels } from './routes/admin/Channels'
import { NotFound } from './routes/NotFound'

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
            <Route path="/invitations/:token" element={<AcceptInvitation />} />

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
              <Route path="logs" element={<Logs />} />
              <Route path="metrics" element={<Metrics />} />
              <Route path="profiles" element={<Profiles />} />
              <Route path="changes" element={<Changes />} />
              <Route path="alerts" element={<Alerts />} />
              <Route path="slos" element={<SLOs />} />
              <Route path="incidents" element={<Incidents />} />
              <Route path="incidents/:id" element={<IncidentDetail />} />
              <Route path="traces/:traceId" element={<TraceDetail />} />
              {/* The list of services is the index; a named one is its own page. */}
              <Route path="services" element={<Navigate to="/" replace />} />
              <Route path="services/:name" element={<ServiceDetail />} />
              <Route path="dashboards" element={<Dashboards />} />
              {/* The editor is its own route rather than a mode flag: a half-built
                  dashboard is a URL somebody comes back to. */}
              <Route path="dashboards/:id" element={<DashboardView />} />
              <Route path="dashboards/:id/edit" element={<DashboardEditor />} />
              <Route path="setup" element={<Setup />} />
              <Route path="guide" element={<Guide />} />
              <Route path="glossary" element={<Glossary />} />
              <Route path="admin" element={<AdminLayout />}>
                <Route index element={<Navigate to="/admin/users" replace />} />
                <Route path="users" element={<Users />} />
                <Route path="invitations" element={<Invitations />} />
                <Route path="teams" element={<Teams />} />
                <Route path="keys" element={<ApiKeys />} />
                <Route path="registry" element={<Registry />} />
                <Route path="repositories" element={<Repositories />} />
                <Route path="settings" element={<Settings />} />
                <Route path="rules" element={<AlertRules />} />
                <Route path="channels" element={<Channels />} />
                <Route path="audit" element={<Audit />} />
              </Route>
              <Route path="*" element={<NotFound />} />
            </Route>
            </Routes>
          </AuthProvider>
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  )
}
