import { expect, it } from 'vitest'
import { render } from '@testing-library/react'

import { HealthBadge } from './primitives'

// The badge prints its state; the dot beside it must not say it a second time.
it('names the health once', () => {
  const { container } = render(<HealthBadge health="critical" />)
  expect(container.querySelectorAll('[role="img"]')).toHaveLength(0)
  expect(container.textContent).toBe('Critical')
})
