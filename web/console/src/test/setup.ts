import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'

// A render here is the whole app: the router, the provider and two stubbed
// requests. On a loaded machine that is comfortably past the one second
// Testing Library waits by default, and a timeout there is a slow box, not a
// broken page.
configure({ asyncUtilTimeout: 5000 })

afterEach(() => {
  cleanup()
})
