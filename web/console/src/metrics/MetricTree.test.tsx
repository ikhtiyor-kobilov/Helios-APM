import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { MetricTree } from './MetricTree'

const MANY = Array.from({ length: 60 }, (_, i) => `jvm.pool${i}.used`).concat(['http.server.request.duration'])

describe('MetricTree', () => {
  it('starts a long list folded, with the shown metric’s folders open', () => {
    render(<MetricTree names={MANY} selected="http.server.request.duration" searching={false} onPick={() => {}} />)
    expect(screen.getByRole('button', { name: 'http.server.request.duration' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'jvm.pool3.used' })).not.toBeInTheDocument()
  })

  it('opens a folder in place and picks a metric by its full name', async () => {
    const onPick = vi.fn()
    render(<MetricTree names={MANY} selected="" searching={false} onPick={onPick} />)
    await userEvent.click(screen.getByRole('button', { name: /^jvm/ }))
    await userEvent.click(screen.getByRole('button', { name: 'jvm.pool3.used' }))
    expect(onPick).toHaveBeenCalledWith('jvm.pool3.used')
  })

  it('shows everything a search matched', () => {
    render(<MetricTree names={MANY} selected="" searching onPick={() => {}} />)
    expect(screen.getByRole('button', { name: 'jvm.pool59.used' })).toBeInTheDocument()
  })
})
