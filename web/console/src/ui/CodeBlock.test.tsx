import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { CodeBlock } from './CodeBlock'

describe('CodeBlock', () => {
  it('shows the text coloured, with a copy button', () => {
    const { container } = render(<CodeBlock text="select 1" lang="sql" />)
    expect(container.querySelector('pre')).toHaveTextContent('select 1')
    expect(container.querySelector('.syn-keyword')).toHaveTextContent('select')
    expect(screen.getByRole('button', { name: 'Copy' })).toBeInTheDocument()
  })
})
