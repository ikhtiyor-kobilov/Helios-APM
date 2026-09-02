import { Navigate, Route, Routes } from 'react-router'

import { AppShell } from './shell/AppShell'
import { QueryProvider } from './state/query'
import { Overview } from './routes/Overview'
import { ServiceMap } from './routes/ServiceMap'
import { Traces } from './routes/Traces'
import { Changes } from './routes/Changes'
import { TraceDetail } from './routes/TraceDetail'
import { ServiceDetail } from './routes/ServiceDetail'
import { NotFound } from './routes/NotFound'

export function App() {
  return (
    <QueryProvider>
      <Routes>
        <Route element={<AppShell />}>
          <Route index element={<Overview />} />
          <Route path="map" element={<ServiceMap />} />
          <Route path="traces" element={<Traces />} />
          <Route path="changes" element={<Changes />} />
          <Route path="traces/:traceId" element={<TraceDetail />} />
          {/* The list of services is the index; a named one is its own page. */}
          <Route path="services" element={<Navigate to="/" replace />} />
          <Route path="services/:name" element={<ServiceDetail />} />
          <Route path="*" element={<NotFound />} />
        </Route>
      </Routes>
    </QueryProvider>
  )
}
