import { describe, expect, it } from 'vitest'

import { describe as describeNode, identify, languageOf, technologyOf } from './technology'

/*
 * What a node is, and the line the map must never cross: every answer here
 * comes from an attribute the instrumentation set, and nothing is inferred
 * from a name.
 */

describe('technologyOf', () => {
  it('reads the semantic-convention values', () => {
    expect(technologyOf('postgresql')?.shape).toBe('database')
    expect(technologyOf('redis')?.shape).toBe('cache')
    expect(technologyOf('kafka')?.shape).toBe('queue')
  })

  it('accepts the spellings that also arrive', () => {
    // The conventions were renamed once and no two libraries moved on the same
    // day. An alias table here keeps the raw attribute on the span intact.
    expect(technologyOf('postgres')?.id).toBe('postgresql')
    expect(technologyOf('AWS.DynamoDB')?.id).toBe('dynamodb')
    expect(technologyOf('  MongoDB ')?.id).toBe('mongodb')
  })

  it('does not invent an answer for something it has never heard of', () => {
    expect(technologyOf('bigtable')).toBeUndefined()
    expect(technologyOf('')).toBeUndefined()
  })
})

describe('languageOf', () => {
  it('maps the SDK languages, including the ones with two names', () => {
    expect(languageOf('go')?.label).toBe('Go')
    expect(languageOf('javascript')?.id).toBe('nodejs')
    expect(languageOf('c#')?.id).toBe('dotnet')
  })
})

describe('identify', () => {
  it('prefers what the calls named over what the resource named', () => {
    // A node that is both is a database somebody instrumented, and it should
    // be drawn as a database.
    const tech = identify({
      kind: 'service',
      facet: { technology: 'postgresql', language: 'go' },
    })
    expect(tech.id).toBe('postgresql')
  })

  it('falls back to the shape of the connection when nothing described it', () => {
    expect(identify({ kind: 'infrastructure', connection_type: 'db' }).shape).toBe('database')
    expect(identify({ kind: 'infrastructure', connection_type: 'messaging' }).shape).toBe('queue')
    expect(identify({ kind: 'infrastructure', connection_type: 'http' }).shape).toBe('external')
  })

  it('never guesses a database from a name', () => {
    const tech = identify({ kind: 'service', facet: {}, connection_type: '' })
    expect(tech.shape).toBe('service')
  })
})

describe('describe', () => {
  it('lists only what was actually reported', () => {
    expect(
      describeNode({ kind: 'service', facet: { language: 'go', runtime: 'go', runtime_version: '1.25' } }),
    ).toEqual(['Go', 'go 1.25'])

    // No row of dashes for a service whose SDK set nothing: an empty list is
    // the honest answer and the panel has a sentence for it.
    expect(describeNode({ kind: 'service' })).toEqual([])
  })

  it('names a runtime without a version rather than inventing one', () => {
    expect(describeNode({ kind: 'service', facet: { runtime: 'OpenJDK' } })).toEqual(['OpenJDK'])
  })
})
