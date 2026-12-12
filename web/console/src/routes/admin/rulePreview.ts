import type { AlertRule, LogVolumePoint, REDPoint, SyntheticResult } from '../../lib/api'
import { formatClock, formatCount, formatDecimal } from '../../lib/format'

/*
 * "What would this rule have done yesterday?"
 *
 * A rule nobody can test is a rule that gets written, forgotten, and then
 * silenced permanently the first night it pages six times. The preview replays
 * the last day of the same series the evaluator reads and counts the episodes
 * it would have fired on — an episode being a run of buckets that breached for
 * at least the rule's `for` window, which is exactly the evaluator's own
 * ok → pending → firing rule.
 *
 * It runs in the browser rather than behind an endpoint because it needs no
 * data the console cannot already fetch, and a preview that costs a round trip
 * per keystroke is a preview nobody presses twice.
 */

export interface RulePreview {
  /** Separate episodes the rule would have fired on. */
  episodes: number
  /** The worst value seen inside a breaching episode, in the metric's own
   *  unit, or null when nothing breached. */
  worst: number | null
  /** True when the answer is an approximation rather than the evaluator's own
   *  arithmetic. See `baseline_deviation` below. */
  approximate: boolean
  /** False for a kind this cannot replay at all. */
  supported: boolean
  /** A synthetic rule whose check recorded no run in the day. */
  noRuns?: boolean
  /** Set when the replay covers less than the day: the oldest run it had. */
  since?: string
  /** How many days were replayed: 1 unless the week was asked for. */
  days?: number
  /** Where each episode began, as a 0..1 share of the replayed span — the
   *  ticks of the strip drawn under the sentence, so "4×" shows whether that
   *  was one bad night or every afternoon. */
  marks?: number[]
}

const UNSUPPORTED: RulePreview = { episodes: 0, worst: null, approximate: false, supported: false }

/** The value the evaluator would read out of one bucket. Latency is in
 *  nanoseconds, an error rate is a 0..1 fraction, a rate is per second — the
 *  same units `internal/alerting` compares against. */
function metricValue(metric: AlertRule['definition']['metric'], point: REDPoint): number {
  switch (metric) {
    case 'latency_p50':
      return point.latency.p50_ns
    case 'error_rate':
      return point.error_rate
    case 'rate':
      return point.calls_per_sec
    case 'latency_p99':
    default:
      return point.latency.p99_ns
  }
}

/** The kinds a service's RED series can replay. A health, synthetic or log
 *  rule is not judged on it: replaying one as a baseline rule over latency
 *  printed an answer about a different condition. */
const RED_KINDS = new Set(['threshold', 'baseline_deviation', 'heartbeat'])

export function previewRule(rule: AlertRule, points: REDPoint[], stepSeconds: number): RulePreview {
  if (stepSeconds <= 0 || !RED_KINDS.has(rule.kind)) return UNSUPPORTED

  // The evaluator reads a five-minute window, so a percentile is judged on
  // the calls of the buckets that window covers.
  const span = Math.max(1, Math.round(EVAL_WINDOW_SECONDS / stepSeconds))
  const windowCalls = points.map((_, index) =>
    points.slice(Math.max(0, index - span + 1), index + 1).reduce((total, p) => total + p.calls, 0),
  )
  const breaches = points.map((point, index) => breached(rule, point, points, windowCalls[index]!))
  const values = points.map((point) => metricValue(rule.definition.metric, point))

  // A bucket is one sample of a condition; an episode is the condition holding
  // long enough to matter. Buckets are counted, not seconds, so a run has to
  // cover the `for` window at this resolution to count.
  const needed = Math.max(1, Math.ceil(rule.for_seconds / stepSeconds))

  let episodes = 0
  let run = 0
  let worst: number | null = null
  const marks: number[] = []
  const below = rule.definition.comparator === '<'

  for (let index = 0; index <= breaches.length; index += 1) {
    if (index < breaches.length && breaches[index]) {
      run += 1
      if (run === needed) marks.push((index - run + 1) / breaches.length)
      if (run >= needed) {
        const value = values[index]
        if (worst === null || (below ? value < worst : value > worst)) worst = value
      }
      continue
    }
    if (run >= needed) episodes += 1
    run = 0
  }

  return {
    episodes,
    worst: rule.kind === 'heartbeat' ? null : worst,
    approximate: rule.kind === 'baseline_deviation',
    supported: true,
    marks,
  }
}

/** The evaluator's window (`internal/alerting` defaultWindow). */
const EVAL_WINDOW_SECONDS = 300

/** The fewest calls a percentile is judged on, as `alerting.minCallsFor`:
 *  below 1/(1-q) of them the slowest call is the percentile. */
function minCallsFor(metric: AlertRule['definition']['metric']): number {
  switch (metric) {
    case 'latency_p99':
      return 100
    case 'latency_p50':
      return 2
    default:
      return 0
  }
}

function breached(rule: AlertRule, point: REDPoint, all: REDPoint[], windowCalls: number): boolean {
  if (rule.kind === 'heartbeat') return point.calls === 0
  // No traffic is not a breach of a threshold: there is no measurement to
  // compare, and treating an empty bucket as a zero would fire every rule with
  // a `below` comparator every night.
  if (point.calls === 0) return false
  if (windowCalls < minCallsFor(rule.definition.metric)) return false

  const value = metricValue(rule.definition.metric, point)
  if (rule.kind === 'threshold') {
    const bound = rule.definition.threshold ?? 0
    return rule.definition.comparator === '<' ? value < bound : value > bound
  }

  // baseline_deviation, approximately. The evaluator fits a seasonal model; the
  // preview has one day of one series and uses its mean and standard deviation
  // instead. That answers "roughly how noisy is this rule" and nothing finer,
  // which is why the result is flagged as approximate.
  const sigma = rule.definition.sigma ?? 3
  const populated = all.filter((candidate) => candidate.calls > 0)
  if (populated.length < 2) return false
  const samples = populated.map((candidate) => metricValue(rule.definition.metric, candidate))
  const mean = samples.reduce((total, sample) => total + sample, 0) / samples.length
  const variance = samples.reduce((total, sample) => total + (sample - mean) ** 2, 0) / samples.length
  const deviation = Math.sqrt(variance)
  if (deviation === 0) return false
  return Math.abs(value - mean) > sigma * deviation
}

/**
 * A log_match rule replayed on the day's line counts. The evaluator counts
 * the matching lines in a sliding five-minute window every thirty seconds;
 * the preview counts them in fixed five-minute buckets (the volume endpoint
 * with the rule's own search, level and attributes), so a burst that straddles
 * two buckets can be split, and the answer is marked approximate. A bucket
 * with no line is a zero, as it is for the evaluator: a "below" rule fires on
 * silence.
 */
export function previewLogRule(rule: AlertRule, points: LogVolumePoint[], stepSeconds: number): RulePreview {
  if (stepSeconds <= 0) return UNSUPPORTED
  const threshold = rule.definition.threshold ?? 0
  const below = rule.definition.comparator === '<'
  const needed = Math.max(1, Math.ceil(rule.for_seconds / stepSeconds))

  let episodes = 0
  let run = 0
  let worst: number | null = null
  const marks: number[] = []
  for (let index = 0; index <= points.length; index += 1) {
    const count = index < points.length ? points[index]!.total : null
    if (count !== null && (below ? count < threshold : count > threshold)) {
      run += 1
      if (run === needed) marks.push((index - run + 1) / points.length)
      if (run >= needed && (worst === null || (below ? count < worst : count > worst))) worst = count
      continue
    }
    if (run >= needed) episodes += 1
    run = 0
  }
  return { episodes, worst, approximate: true, supported: true, marks }
}

/** The window the evaluator measures a check's availability over
 *  (`internal/alerting` defaultWindow). */
const SYNTHETIC_WINDOW_MS = 5 * 60 * 1000

/**
 * A synthetic rule replayed on its check's recorded runs. At each run the
 * share of runs that passed in the five minutes before it is compared with the
 * rule's floor (no floor: every run must pass), and a run of breaches that
 * lasts the rule's `for` window is one episode. The evaluator asks the same
 * question every thirty seconds; the preview asks it once a run, so it is
 * marked approximate.
 *
 * `truncated` says the API stopped at its limit before `from`: the preview
 * then covers only from the oldest run it got, and says so in `since`.
 */
export function previewSyntheticRule(
  rule: AlertRule,
  results: readonly SyntheticResult[],
  from: Date,
  truncated: boolean,
): RulePreview {
  const runs = results
    .map((result) => ({ at: Date.parse(result.at), ok: result.ok }))
    .filter((run) => Number.isFinite(run.at) && run.at >= from.getTime())
    .sort((a, b) => a.at - b.at)
  if (runs.length === 0) return { episodes: 0, worst: null, approximate: false, supported: true, noRuns: true }

  const threshold = rule.definition.threshold ?? 0
  const floor = threshold > 0 ? threshold : 1
  const forMs = rule.for_seconds * 1000

  let episodes = 0
  let worst: number | null = null
  let oldest = 0
  let passed = 0
  let breachSince: number | null = null
  let fired = false
  for (let index = 0; index < runs.length; index += 1) {
    const run = runs[index]!
    if (run.ok) passed += 1
    while (runs[oldest]!.at <= run.at - SYNTHETIC_WINDOW_MS) {
      if (runs[oldest]!.ok) passed -= 1
      oldest += 1
    }
    const share = passed / (index - oldest + 1)
    if (share < floor) {
      if (breachSince === null) breachSince = run.at
      if (run.at - breachSince >= forMs) {
        fired = true
        if (worst === null || share < worst) worst = share
      }
      continue
    }
    if (fired) episodes += 1
    breachSince = null
    fired = false
  }
  if (fired) episodes += 1

  return {
    episodes,
    worst,
    approximate: true,
    supported: true,
    ...(truncated ? { since: new Date(runs[0]!.at).toISOString() } : {}),
  }
}

/** The preview in the words the table shows it in. */
export function describePreview(
  t: (key: string, params?: Record<string, string | number>) => string,
  rule: AlertRule,
  preview: RulePreview,
): string {
  if (!preview.supported) return t('rules.preview.unsupported')
  if (preview.noRuns) return t('rules.preview.noRuns')
  // A replay shorter than the day says from when, not "in the last day".
  const since = preview.since ? 'Since' : preview.days === 7 ? 'Week' : ''
  const at: Record<string, string> = preview.since ? { at: formatClock(preview.since) } : {}
  if (preview.episodes === 0) return t(`rules.preview.never${since}`, at)
  const approx = preview.approximate ? '≈ ' : ''
  if (preview.worst === null) return t(`rules.preview.fired${since}`, { approx, count: preview.episodes, ...at })
  return t(`rules.preview.firedWorst${since}`, {
    approx,
    count: preview.episodes,
    ...at,
    worst:
      rule.kind === 'log_match'
        ? t('rules.preview.lines', { count: formatCount(preview.worst) })
        : rule.kind === 'synthetic'
          ? t('rules.preview.passed', { share: `${formatDecimal(preview.worst * 100, 0)}%` })
          : formatMetric(rule.definition.metric, preview.worst),
  })
}

/** The same rendering `alerting.FormatMetric` does on the server, so a preview
 *  and an alert message do not disagree about what 2.4 seconds looks like. */
export function formatMetric(metric: AlertRule['definition']['metric'], value: number): string {
  switch (metric) {
    case 'error_rate':
      return `${formatDecimal(value * 100, 2)}%`
    case 'rate':
      return `${formatDecimal(value, 1)}/s`
    default: {
      const ms = value / 1e6
      return ms >= 1000 ? `${formatDecimal(ms / 1000, 2)}s` : `${Math.round(ms)}ms`
    }
  }
}
