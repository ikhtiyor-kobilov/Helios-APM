import { readFileSync } from 'node:fs'

import { render } from '@testing-library/react'
import { expect, it } from 'vitest'

import { BrandMark } from './BrandMark'

it('draws the same star in the shell and in every favicon', () => {
  const { container } = render(<BrandMark />)
  const mark = container.querySelector('.brand-mark')
  expect(mark?.getAttribute('aria-hidden')).toBe('true')

  const star = container.querySelector('path')?.getAttribute('d')
  expect(star).toBeTruthy()
  for (const icon of ['public/favicon.svg', 'public/favicon-alert.svg', '../landing/public/favicon.svg']) {
    expect(readFileSync(icon, 'utf8'), icon).toContain(star)
  }
})
