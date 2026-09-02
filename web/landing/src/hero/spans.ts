/*
 * The spans flowing through the hero graph.
 *
 * Every particle is one request travelling one edge: it is emitted at the
 * caller, moves at its own speed, and either arrives and disappears or fails
 * and decays where it stopped. That is the whole claim the page makes above
 * the fold — this is what your traffic looks like — so the simulation obeys
 * the same rules the product reports rather than drifting prettily.
 *
 * It is deterministic. The seed is fixed, so two people opening the page see
 * the same field, a screenshot can be reproduced, and the tests below can
 * assert on exact positions instead of on statistics.
 */

import type { HeroEdge } from './topology'

export interface Span {
  /** Index into the edge list the flow was built from. */
  edge: number
  /** How far along that edge, 0..1. */
  t: number
  /** Progress per second. */
  speed: number
  error: boolean
  /** 1 while alive. An errored span holds at the far end and fades to 0. */
  fade: number
}

export interface FlowOptions {
  seed?: number
  /** Spans per second emitted on an edge of weight 1. */
  rate?: number
  /** Upper bound on live spans. A tab left open for a day must not accumulate
   *  work; when the field is full, emission simply stops. */
  maxSpans?: number
  /** How long an errored span lingers before it is gone. */
  decaySeconds?: number
}

const DEFAULT_SEED = 0x5eed
const DEFAULT_RATE = 5.5
const DEFAULT_MAX_SPANS = 420
const DEFAULT_DECAY = 1.4

/** The longest slice of time the simulation will advance in one go.
 *
 *  A backgrounded tab returns with several seconds of unspent time, and
 *  advancing that in one step would teleport every span past its own edge and
 *  emit a burst of hundreds. Time beyond this is dropped, not queued: the
 *  field is a picture of now, and nobody was watching. */
const MAX_STEP = 0.05

/** Spread of individual speeds. Identical speeds read as a marching column
 *  rather than as traffic. */
const SPEED_BASE = 0.26
const SPEED_SPREAD = 0.5

export class SpanFlow {
  readonly spans: Span[] = []

  private readonly edges: readonly HeroEdge[]
  private readonly rate: number
  private readonly maxSpans: number
  private readonly decaySeconds: number
  private readonly pending: number[]
  private readonly random: () => number

  constructor(edges: readonly HeroEdge[], options: FlowOptions = {}) {
    this.edges = edges
    this.rate = options.rate ?? DEFAULT_RATE
    this.maxSpans = options.maxSpans ?? DEFAULT_MAX_SPANS
    this.decaySeconds = options.decaySeconds ?? DEFAULT_DECAY
    this.pending = edges.map(() => 0)
    this.random = mulberry32(options.seed ?? DEFAULT_SEED)
  }

  /** Advances the field by dt seconds, emitting, moving and retiring spans. */
  step(dt: number): void {
    if (!Number.isFinite(dt) || dt <= 0) return

    let remaining = Math.min(dt, MAX_STEP * 4)
    while (remaining > 0) {
      const slice = Math.min(remaining, MAX_STEP)
      this.advance(slice)
      this.emit(slice)
      remaining -= slice
    }
  }

  private advance(dt: number): void {
    let kept = 0
    for (const span of this.spans) {
      span.t += span.speed * dt

      if (span.t < 1) {
        this.spans[kept++] = span
        continue
      }

      // A successful call is finished the moment it arrives; a failed one is
      // the thing the reader is meant to notice, so it stays where it died
      // long enough to be seen.
      if (!span.error) continue

      span.t = 1
      span.fade -= dt / this.decaySeconds
      if (span.fade > 0) this.spans[kept++] = span
    }
    this.spans.length = kept
  }

  private emit(dt: number): void {
    for (let index = 0; index < this.edges.length; index++) {
      const edge = this.edges[index]!
      this.pending[index] = (this.pending[index] ?? 0) + edge.weight * this.rate * dt

      while ((this.pending[index] ?? 0) >= 1) {
        this.pending[index] = (this.pending[index] ?? 0) - 1
        if (this.spans.length >= this.maxSpans) {
          // Full: drop the credit rather than carrying it, or the field would
          // fire a burst the moment room appears.
          this.pending[index] = 0
          break
        }
        this.spans.push({
          edge: index,
          t: 0,
          speed: SPEED_BASE * (1 - SPEED_SPREAD / 2 + this.random() * SPEED_SPREAD),
          error: this.random() < edge.errorRate,
          fade: 1,
        })
      }
    }
  }
}

/** A small, fast, seedable PRNG. Not cryptographic, and does not need to be:
 *  the requirement is that the same seed draws the same picture on every
 *  machine, which Math.random cannot promise. */
export function mulberry32(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = state
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}
