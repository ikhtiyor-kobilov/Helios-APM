import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'

// A render here is the whole app: the router, the provider, two stubbed
// requests, and — since the routes became `lazy` imports — Vite transforming
// the route's module the first time a file asks for it. With the workers
// running in parallel that first query in a file was measured at seven
// seconds on this host, so five was failing the assertion that happened to be
// first rather than the page. A timeout here is a slow box, not a broken page.
configure({ asyncUtilTimeout: 15000 })

afterEach(() => {
  cleanup()
})
