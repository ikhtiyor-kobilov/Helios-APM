import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'

import { loadCatalog } from '../i18n/catalogs'

// A render here is the whole app: the router, the provider, two stubbed
// requests, and — since the routes became `lazy` imports — Vite transforming
// the route's module the first time a file asks for it. With the workers
// running in parallel that first query in a file was measured at seven
// seconds on this host, so five was failing the assertion that happened to be
// first rather than the page. A timeout here is a slow box, not a broken page.
configure({ asyncUtilTimeout: 15000 })

// jsdom's screen is 1024 wide and cannot be made wider, which is the tablet
// layout. Without matchMedia the pages take their desktop one, which is what
// these tests describe; a test about a narrower screen stubs it.
Reflect.deleteProperty(window, 'matchMedia')

afterEach(() => {
  cleanup()
})

// Every catalogue up front: a test renders in whatever language it names, and
// the app's own preload (main.tsx) is not part of a component test.
await Promise.all([loadCatalog('uz'), loadCatalog('ru')])
