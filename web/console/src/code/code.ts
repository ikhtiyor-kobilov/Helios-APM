/*
 * The arithmetic and the ordering behind the code panels.
 *
 * Everything here is pure. The engine already decided what is true — which
 * locations are hot, which findings intersect them, what a proof concludes —
 * and this decides only what is shown, in what order, and what a link points
 * at. Those are the decisions a test can hold still.
 */

import type {
  BlameLine,
  CodeAnalysis,
  CodeDiagnosis,
  CodeHotspot,
  CodeMeasurement,
  CodeProof,
  Repository,
} from '../lib/api'

/* --- diagnoses ------------------------------------------------------------- */

export type DiagnosisGroupID = 'confirmed' | 'measured' | 'static'

export interface DiagnosisGroup {
  id: DiagnosisGroupID
  /** Catalogue keys, not words: this is a pure module and the grouping runs
   *  before anything has been rendered, so it cannot know the locale. */
  labelKey: string
  /** Why this group is worth reading, in the operator's terms rather than the
   *  engine's. */
  noteKey: string
  diagnoses: CodeDiagnosis[]
}

/*
 * Three groups, in one fixed order, and the order is the argument:
 *
 *   confirmed — the runtime is paying for a defect the rules already name
 *   measured  — the runtime is paying for something no rule names
 *   static    — a rule names something the runtime is not paying for
 *
 * A page that sorted purely by score would mix the third into the first as
 * soon as a critical rule fired on a cold file, and the whole claim of this
 * feature is that those are not the same kind of fact.
 */
export function groupDiagnoses(diagnoses: CodeDiagnosis[] | null | undefined): DiagnosisGroup[] {
  const groups: DiagnosisGroup[] = [
    {
      id: 'confirmed',
      labelKey: 'code.group.confirmed',
      noteKey: 'code.group.confirmed.note',
      diagnoses: [],
    },
    {
      id: 'measured',
      labelKey: 'code.group.measured',
      noteKey: 'code.group.measured.note',
      diagnoses: [],
    },
    {
      id: 'static',
      labelKey: 'code.group.static',
      noteKey: 'code.group.static.note',
      diagnoses: [],
    },
  ]
  for (const diagnosis of diagnoses ?? []) {
    const hasStatic = (diagnosis.static?.length ?? 0) > 0
    const hasRuntime = Boolean(diagnosis.runtime)
    const group = hasStatic && hasRuntime ? groups[0] : hasRuntime ? groups[1] : groups[2]
    group.diagnoses.push(diagnosis)
  }
  for (const group of groups) {
    group.diagnoses.sort((a, b) => b.score - a.score)
  }
  return groups.filter((group) => group.diagnoses.length > 0)
}

/** Finds the proof that belongs to a location. Line first, then the file
 *  alone: a proof asked at function granularity carries line 0, and dropping
 *  it would leave the row that has an argument looking like one that has
 *  none. */
export function proofFor(
  proofs: CodeProof[] | null | undefined,
  location: { file: string; line: number },
): CodeProof | undefined {
  const candidates = proofs ?? []
  return (
    candidates.find((proof) => proof.file === location.file && proof.line === location.line) ??
    candidates.find((proof) => proof.file === location.file && proof.line === 0)
  )
}

/* --- hotspots -------------------------------------------------------------- */

export interface ScoreBar {
  label: string
  earned: number
  /** The most this term can contribute, so a bar can be drawn to scale rather
   *  than to the largest value that happens to be on the page. */
  weight: number
}

/*
 * The four terms of a hotspot score, with the weights the engine uses.
 *
 * They are repeated here rather than sent per hotspot because they are
 * constants of the scoring function, and a console that invented its own
 * denominators would draw bars that do not add up to the score beside them.
 * The Go side owns these numbers: internal/code/hotspot.go.
 */
export const HOTSPOT_WEIGHTS = { error: 40, latency: 25, frequency: 15, change: 20 }

export function scoreBars(hotspot: CodeHotspot): ScoreBar[] {
  return [
    { label: 'errors', earned: hotspot.runtime_error_score, weight: HOTSPOT_WEIGHTS.error },
    { label: 'latency', earned: hotspot.latency_score, weight: HOTSPOT_WEIGHTS.latency },
    { label: 'frequency', earned: hotspot.frequency_score, weight: HOTSPOT_WEIGHTS.frequency },
    { label: 'recency', earned: hotspot.change_score, weight: HOTSPOT_WEIGHTS.change },
  ]
}

/** The share of executions that failed, as a number, or null when nothing ran
 *  there. Null and zero are different: one is "no data", the other is "no
 *  failures", and a panel that renders both as 0% is lying about one of them. */
export function failureRate(hotspot: CodeHotspot): number | null {
  if (!hotspot.executions) return null
  return (hotspot.errors / hotspot.executions) * 100
}

/*
 * A measurement is the evidence a proof rests on, so it is rendered exactly.
 *
 * The abbreviations used elsewhere in the console — 81.3k, 4.1k — are a
 * reading aid for a dashboard, and here they would round the very number the
 * conclusion turns on: a 4100ms p99 against a 3000ms timeout is an argument,
 * and "4.1k against 3k" is a shrug. Separators are forced to en-US so the same
 * proof reads the same in every locale a screenshot is pasted into.
 */
export function measurementText(measurement: CodeMeasurement): string {
  const value = Number.isInteger(measurement.value)
    ? measurement.value.toLocaleString('en-US')
    : measurement.value.toLocaleString('en-US', { maximumFractionDigits: 1 })
  return measurement.unit ? `${value} ${measurement.unit}` : value
}

/* --- locations ------------------------------------------------------------- */

/** `internal/pay/client.go:184` — the form a developer can paste into an
 *  editor, with the repository root left off because every path here is
 *  already relative to it. */
export function locationLabel(location: { file: string; line?: number }): string {
  if (!location.line) return location.file
  return `${location.file}:${location.line}`
}

/** The last two path segments, for a column too narrow for the whole path.
 *  Never the basename alone: half a monorepo is called client.go. */
export function shortPath(file: string): string {
  const parts = file.split('/').filter(Boolean)
  if (parts.length <= 2) return file
  return `…/${parts.slice(-2).join('/')}`
}

/*
 * A link into the provider's own UI, at the indexed commit rather than the
 * default branch: the line numbers came from that commit, and pointing at HEAD
 * would silently drift off the line the incident is about.
 *
 * Returns null when there is nothing safe to build — a local clone has no web
 * UI, and a repository indexed at no commit has no permalink.
 */
export function sourceLink(
  repository: Repository | null | undefined,
  location: { file: string; line?: number },
): string | null {
  if (!repository || !location.file) return null
  const commit = repository.indexed_commit
  if (!commit) return null
  const base = repository.url.replace(/\.git$/, '').replace(/\/+$/, '')
  const line = location.line ? location.line : 0
  switch (repository.provider) {
    case 'github':
      return `${base}/blob/${commit}/${location.file}${line ? `#L${line}` : ''}`
    case 'gitlab':
      return `${base}/-/blob/${commit}/${location.file}${line ? `#L${line}` : ''}`
    case 'bitbucket':
      return `${base}/src/${commit}/${location.file}${line ? `#lines-${line}` : ''}`
    default:
      return null
  }
}

/* --- blame ----------------------------------------------------------------- */

export interface BlameGroup {
  sha: string
  author: string
  when: string
  summary?: string
  lines: BlameLine[]
}

/** Folds consecutive lines from one commit together.
 *
 *  Blame output repeats the commit on every line, and a panel that repeats it
 *  too turns a six-line function into six identical rows of metadata with the
 *  code hidden between them. */
export function groupBlame(lines: BlameLine[] | null | undefined): BlameGroup[] {
  const groups: BlameGroup[] = []
  for (const line of lines ?? []) {
    const last = groups[groups.length - 1]
    if (last && last.sha === line.sha) {
      last.lines.push(line)
      continue
    }
    groups.push({
      sha: line.sha,
      author: line.author,
      when: line.when,
      ...(line.summary ? { summary: line.summary } : {}),
      lines: [line],
    })
  }
  return groups
}

/* --- the panel's own state ------------------------------------------------- */

export type CodePanelState =
  | { kind: 'loading' }
  /** Nothing is connected for this service. It is the common case, not a
   *  failure, and the fix is a repository rather than a retry. */
  | { kind: 'unmapped' }
  /** The instance has no telemetry store, so nothing can be measured at all. */
  | { kind: 'unmeasurable' }
  | { kind: 'error'; message: string }
  /** A repository is connected and nothing executed a mapped line in the
   *  window — which usually means the SDK is not emitting code attributes.
   *  The repository is optional because this state is reachable from a
   *  response that carries no analysed repository at all, and a panel that
   *  reads a field off it would crash on the one payload it exists to
   *  handle. */
  | { kind: 'empty'; repository?: Repository }
  | { kind: 'ready'; analysis: CodeAnalysis }

export function panelState(input: {
  loading: boolean
  status?: number
  message?: string
  analysis?: CodeAnalysis | null
}): CodePanelState {
  if (input.loading) return { kind: 'loading' }
  if (input.status === 404) return { kind: 'unmapped' }
  if (input.status === 503) return { kind: 'unmeasurable' }
  if (input.message) return { kind: 'error', message: input.message }
  if (!input.analysis) return { kind: 'error', message: 'no analysis was returned' }
  if ((input.analysis.hotspots?.length ?? 0) === 0 && (input.analysis.diagnoses?.length ?? 0) === 0) {
    return input.analysis.repository
      ? { kind: 'empty', repository: input.analysis.repository }
      : { kind: 'empty' }
  }
  return { kind: 'ready', analysis: input.analysis }
}
