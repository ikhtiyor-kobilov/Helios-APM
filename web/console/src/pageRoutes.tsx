import { lazy } from 'react'
import { Route } from 'react-router'

import { SectionGate } from './auth/guards'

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
 *
 * In a file of its own because two things render these routes: the shell, and
 * every window opened over it.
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
const Resources = lazy(() => import('./routes/Resources').then((m) => ({ default: m.Resources })))
const Databases = lazy(() => import('./routes/Databases').then((m) => ({ default: m.Databases })))
const WeeklyReport = lazy(() => import('./routes/WeeklyReport').then((m) => ({ default: m.WeeklyReport })))
const Traces = lazy(() => import('./routes/Traces').then((m) => ({ default: m.Traces })))
const Logs = lazy(() => import('./routes/Logs').then((m) => ({ default: m.Logs })))
const Metrics = lazy(() => import('./routes/Metrics').then((m) => ({ default: m.Metrics })))
const Changes = lazy(() => import('./routes/Changes').then((m) => ({ default: m.Changes })))
const Alerts = lazy(() => import('./routes/Alerts').then((m) => ({ default: m.Alerts })))
const Events = lazy(() => import('./routes/Events').then((m) => ({ default: m.Events })))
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
const AdminLayout = lazy(() => import('./routes/admin/AdminLayout').then((m) => ({ default: m.AdminLayout })))
const AdminHome = lazy(() => import('./routes/admin/AdminHome').then((m) => ({ default: m.AdminHome })))
const UserDetail = lazy(() => import('./routes/admin/UserDetail').then((m) => ({ default: m.UserDetail })))
const AccessMatrix = lazy(() => import('./routes/admin/AccessMatrix').then((m) => ({ default: m.AccessMatrix })))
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
const Agents = lazy(() => import('./routes/admin/Agents').then((m) => ({ default: m.Agents })))
const RumApps = lazy(() => import('./routes/admin/RumApps').then((m) => ({ default: m.RumApps })))
const Experience = lazy(() => import('./rum/Experience').then((m) => ({ default: m.Experience })))
const ExperienceApp = lazy(() => import('./rum/ExperienceApp').then((m) => ({ default: m.ExperienceApp })))
const SystemHealth = lazy(() => import('./routes/admin/System').then((m) => ({ default: m.System })))
const Channels = lazy(() => import('./routes/admin/Channels').then((m) => ({ default: m.Channels })))
const ProblemView = lazy(() => import('./problem/ProblemView').then((m) => ({ default: m.ProblemView })))

export const pageRoutes = (
  <>
  {/* The console opens on an application, or on the list of them. */}
  <Route index element={<Home />} />
  {/* The map is always one application's; without one it is the
      list of applications. */}
  <Route
    path="map"
    element={
      <MapGate>
        <SectionGate>
          <ServiceMap />
        </SectionGate>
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
  <Route path="transactions" element={<SectionGate><Transactions /></SectionGate>} />
  <Route path="tiers" element={<Tiers />} />
  <Route path="transactions/view" element={<SectionGate><TransactionView /></SectionGate>} />
  {/* Everything called but not run, on its own page; the databases
      page still ends with the same section. */}
  <Route path="backends" element={<SectionGate><RemoteServices /></SectionGate>} />
  <Route path="errors" element={<SectionGate><Errors /></SectionGate>} />
  {/* What the users lived through, in their browser or on their phone. */}
  <Route path="experience" element={<SectionGate><Experience /></SectionGate>} />
  <Route path="experience/:app" element={<SectionGate><ExperienceApp /></SectionGate>} />
    <Route path="problem" element={<SectionGate><ProblemView /></SectionGate>} />
  <Route path="performance" element={<SectionGate><Performance /></SectionGate>} />
  <Route path="databases" element={<SectionGate><Databases /></SectionGate>} />
  <Route path="infrastructure" element={<SectionGate><Infrastructure /></SectionGate>} />
  <Route path="resources" element={<SectionGate><Resources /></SectionGate>} />
  <Route path="report" element={<WeeklyReport />} />
  <Route path="traces" element={<SectionGate><Traces /></SectionGate>} />
  <Route path="logs" element={<SectionGate><Logs /></SectionGate>} />
  <Route path="metrics" element={<SectionGate><Metrics /></SectionGate>} />
  <Route path="changes" element={<SectionGate><Changes /></SectionGate>} />
  <Route path="events" element={<SectionGate><Events /></SectionGate>} />
  <Route path="alerts" element={<SectionGate><Alerts /></SectionGate>} />
  <Route path="incidents" element={<SectionGate><Incidents /></SectionGate>} />
  <Route path="incidents/:id" element={<SectionGate><IncidentDetail /></SectionGate>} />
  <Route path="traces/compare" element={<SectionGate><TraceCompare /></SectionGate>} />
  <Route path="traces/:traceId" element={<SectionGate><TraceDetail /></SectionGate>} />
  {/* The list of services, narrowed to the selected application. */}
  <Route path="services" element={<Overview />} />
  <Route path="services/:name" element={<ServiceDetail />} />
  <Route path="dashboards" element={<SectionGate><Dashboards /></SectionGate>} />
  {/* The editor is its own route rather than a mode flag: a half-built
      dashboard is a URL somebody comes back to. */}
  <Route path="dashboards/:id" element={<SectionGate><DashboardView /></SectionGate>} />
  <Route path="dashboards/:id/edit" element={<SectionGate><DashboardEditor /></SectionGate>} />
  <Route path="setup" element={<Setup />} />
  <Route path="guide" element={<Guide />} />
  <Route path="glossary" element={<Glossary />} />
  <Route path="whats-new" element={<WhatsNew />} />
  <Route path="account" element={<Account />} />
  <Route path="admin" element={<AdminLayout />}>
    <Route index element={<AdminHome />} />
    <Route path="users" element={<Users />} />
    <Route path="users/:id" element={<UserDetail />} />
    <Route path="access" element={<AccessMatrix />} />
    <Route path="invitations" element={<Invitations />} />
    <Route path="teams" element={<Teams />} />
    <Route path="keys" element={<ApiKeys />} />
    <Route path="registry" element={<Registry />} />
    <Route path="settings" element={<Settings />} />
    <Route path="rules" element={<AlertRules />} />
    <Route path="policies" element={<Policies />} />
    <Route path="synthetics" element={<Synthetics />} />
    <Route path="agents" element={<Agents />} />
    <Route path="rum" element={<RumApps />} />
    <Route path="channels" element={<Channels />} />
    <Route path="audit" element={<Audit />} />
    <Route path="system" element={<SystemHealth />} />
  </Route>
  <Route path="*" element={<NotFound />} />
  </>
)
