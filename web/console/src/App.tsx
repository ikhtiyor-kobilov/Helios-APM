import { lazy, Suspense } from 'react'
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
import { NotFound } from './routes/NotFound'
// Small and on the first screen of every visit, so not split off like the pages.
import { Home, ListGate, MapGate } from './routes/AppGate'


/*
 * Every page but the first is fetched when it is first opened.
 *
 * The console shipped as one 732KB bundle, so the login form could not be
 * drawn until the browser had also downloaded the map's WebGL renderer, the
 * flamegraph, the dashboard editor and all ten administration screens — none
 * of which a person signing in is about to look at, and half of which most
 * accounts are not allowed to open at all.
 *
 * What stays eager is what somebody can land on cold: the shell, the login
 * screen, the service list behind it, and the not-found page. Everything else
 * is a `lazy` import behind the shell's Suspense boundary, which shows the
 * same spinner a slow page already shows while it loads its data.
 */
const ServiceMap = lazy(() => import('./routes/ServiceMap').then((m) => ({ default: m.ServiceMap })))
const Applications = lazy(() => import('./routes/Applications').then((m) => ({ default: m.Applications })))
const ApplicationView = lazy(() => import('./routes/ApplicationView').then((m) => ({ default: m.ApplicationView })))
const Transactions = lazy(() => import('./routes/Transactions').then((m) => ({ default: m.Transactions })))
const Errors = lazy(() => import('./routes/Errors').then((m) => ({ default: m.Errors })))
const Performance = lazy(() => import('./routes/Performance').then((m) => ({ default: m.Performance })))
const RemoteServices = lazy(() => import('./routes/RemoteServices').then((m) => ({ default: m.RemoteServices })))
const Tiers = lazy(() => import('./routes/Tiers').then((m) => ({ default: m.Tiers })))
const TransactionView = lazy(() => import('./routes/TransactionView').then((m) => ({ default: m.TransactionView })))
const Infrastructure = lazy(() => import('./routes/Infrastructure').then((m) => ({ default: m.Infrastructure })))
const Databases = lazy(() => import('./routes/Databases').then((m) => ({ default: m.Databases })))
const WeeklyReport = lazy(() => import('./routes/WeeklyReport').then((m) => ({ default: m.WeeklyReport })))
const Traces = lazy(() => import('./routes/Traces').then((m) => ({ default: m.Traces })))
const Logs = lazy(() => import('./routes/Logs').then((m) => ({ default: m.Logs })))
const Metrics = lazy(() => import('./routes/Metrics').then((m) => ({ default: m.Metrics })))
const Changes = lazy(() => import('./routes/Changes').then((m) => ({ default: m.Changes })))
const Alerts = lazy(() => import('./routes/Alerts').then((m) => ({ default: m.Alerts })))
const Events = lazy(() => import('./routes/Events').then((m) => ({ default: m.Events })))
const SLOs = lazy(() => import('./routes/SLOs').then((m) => ({ default: m.SLOs })))
const Incidents = lazy(() => import('./routes/Incidents').then((m) => ({ default: m.Incidents })))
const IncidentDetail = lazy(() => import('./routes/IncidentDetail').then((m) => ({ default: m.IncidentDetail })))
const TraceDetail = lazy(() => import('./routes/TraceDetail').then((m) => ({ default: m.TraceDetail })))
const TraceCompare = lazy(() => import('./routes/TraceCompare').then((m) => ({ default: m.TraceCompare })))
const ServiceDetail = lazy(() => import('./routes/ServiceDetail').then((m) => ({ default: m.ServiceDetail })))
const Setup = lazy(() => import('./routes/Setup').then((m) => ({ default: m.Setup })))
const Dashboards = lazy(() => import('./dashboard/Dashboards').then((m) => ({ default: m.Dashboards })))
const DashboardView = lazy(() => import('./dashboard/DashboardView').then((m) => ({ default: m.DashboardView })))
const DashboardEditor = lazy(() => import('./dashboard/DashboardEditor').then((m) => ({ default: m.DashboardEditor })))
const Guide = lazy(() => import('./routes/Guide').then((m) => ({ default: m.Guide })))
const Glossary = lazy(() => import('./routes/Glossary').then((m) => ({ default: m.Glossary })))
const WhatsNew = lazy(() => import('./routes/WhatsNew').then((m) => ({ default: m.WhatsNew })))
const Account = lazy(() => import('./routes/Account').then((m) => ({ default: m.Account })))
const AcceptInvitation = lazy(() => import('./routes/AcceptInvitation').then((m) => ({ default: m.AcceptInvitation })))
const AdminLayout = lazy(() => import('./routes/admin/AdminLayout').then((m) => ({ default: m.AdminLayout })))
const Users = lazy(() => import('./routes/admin/Users').then((m) => ({ default: m.Users })))
const Invitations = lazy(() => import('./routes/admin/Invitations').then((m) => ({ default: m.Invitations })))
const Teams = lazy(() => import('./routes/admin/Teams').then((m) => ({ default: m.Teams })))
const ApiKeys = lazy(() => import('./routes/admin/ApiKeys').then((m) => ({ default: m.ApiKeys })))
const Registry = lazy(() => import('./routes/admin/Registry').then((m) => ({ default: m.Registry })))
const Settings = lazy(() => import('./routes/admin/Settings').then((m) => ({ default: m.Settings })))
const Audit = lazy(() => import('./routes/admin/Audit').then((m) => ({ default: m.Audit })))
const AlertRules = lazy(() => import('./routes/admin/AlertRules').then((m) => ({ default: m.AlertRules })))
const Policies = lazy(() => import('./routes/admin/Policies').then((m) => ({ default: m.Policies })))
const Synthetics = lazy(() => import('./routes/admin/Synthetics').then((m) => ({ default: m.Synthetics })))
const SystemHealth = lazy(() => import('./routes/admin/System').then((m) => ({ default: m.System })))
const Channels = lazy(() => import('./routes/admin/Channels').then((m) => ({ default: m.Channels })))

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

            <Route
              element={
                <RequireAuth>
                  <QueryProvider>
                    <AppShell />
                  </QueryProvider>
                </RequireAuth>
              }
            >
              {/* The console opens on an application, or on the list of them. */}
              <Route index element={<Home />} />
              {/* The map is always one application's; without one it is the
                  list of applications. */}
              <Route
                path="map"
                element={
                  <MapGate>
                    <ServiceMap />
                  </MapGate>
                }
              />
              <Route
                path="applications"
                element={
                  <ListGate>
                    <Applications />
                  </ListGate>
                }
              />
              <Route path="applications/:name" element={<ApplicationView />} />
              {/* Every entry point, narrowed to the selected application. */}
              <Route path="transactions" element={<Transactions />} />
              <Route path="tiers" element={<Tiers />} />
              <Route path="transactions/view" element={<TransactionView />} />
              {/* Everything called but not run, on its own page; the databases
                  page still ends with the same section. */}
              <Route path="backends" element={<RemoteServices />} />
              <Route path="errors" element={<Errors />} />
              <Route path="performance" element={<Performance />} />
              <Route path="databases" element={<Databases />} />
              <Route path="infrastructure" element={<Infrastructure />} />
              <Route path="report" element={<WeeklyReport />} />
              <Route path="traces" element={<Traces />} />
              <Route path="logs" element={<Logs />} />
              <Route path="metrics" element={<Metrics />} />
              <Route path="changes" element={<Changes />} />
              <Route path="events" element={<Events />} />
              <Route path="alerts" element={<Alerts />} />
              <Route path="slos" element={<SLOs />} />
              <Route path="incidents" element={<Incidents />} />
              <Route path="incidents/:id" element={<IncidentDetail />} />
              <Route path="traces/compare" element={<TraceCompare />} />
              <Route path="traces/:traceId" element={<TraceDetail />} />
              {/* The list of services, narrowed to the selected application. */}
              <Route path="services" element={<Overview />} />
              <Route path="services/:name" element={<ServiceDetail />} />
              <Route path="dashboards" element={<Dashboards />} />
              {/* The editor is its own route rather than a mode flag: a half-built
                  dashboard is a URL somebody comes back to. */}
              <Route path="dashboards/:id" element={<DashboardView />} />
              <Route path="dashboards/:id/edit" element={<DashboardEditor />} />
              <Route path="setup" element={<Setup />} />
              <Route path="guide" element={<Guide />} />
              <Route path="glossary" element={<Glossary />} />
              <Route path="whats-new" element={<WhatsNew />} />
              <Route path="account" element={<Account />} />
              <Route path="admin" element={<AdminLayout />}>
                <Route index element={<Navigate to="/admin/users" replace />} />
                <Route path="users" element={<Users />} />
                <Route path="invitations" element={<Invitations />} />
                <Route path="teams" element={<Teams />} />
                <Route path="keys" element={<ApiKeys />} />
                <Route path="registry" element={<Registry />} />
                <Route path="settings" element={<Settings />} />
                <Route path="rules" element={<AlertRules />} />
                <Route path="policies" element={<Policies />} />
                <Route path="synthetics" element={<Synthetics />} />
                <Route path="channels" element={<Channels />} />
                <Route path="audit" element={<Audit />} />
                <Route path="system" element={<SystemHealth />} />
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
