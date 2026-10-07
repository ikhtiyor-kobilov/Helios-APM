import type { LogLine } from '../lib/api'

/*
 * Picking lines out of the stream, and taking them somewhere else.
 *
 * Selection is by line identity rather than by index: the list under it
 * changes as the tail lands and as older pages are loaded, and a selection
 * held by position would quietly move onto different lines.
 */

/** A line's identity for de-duplication and selection. Two lines from one
 *  process in the same nanosecond with the same body are the same line as far
 *  as a reader is concerned, and treating them otherwise would double every
 *  tailed burst. */
export function lineKey(line: LogLine): string {
  return `${line.timestamp}|${line.service}|${line.span_id}|${line.body}`
}

/**
 * The selection after a click on the line at `index`.
 *
 * A plain click toggles one line. A shift-click selects every line between the
 * last plain click and this one, which is how a burst of twenty lines is taken
 * without twenty clicks.
 */
export function toggleSelection(
  selected: ReadonlySet<string>,
  keys: readonly string[],
  index: number,
  range: boolean,
  anchor: number | null,
): Set<string> {
  const next = new Set(selected)
  const key = keys[index]
  if (key === undefined) return next
  if (range && anchor !== null && anchor !== index && keys[anchor] !== undefined) {
    const [from, to] = anchor < index ? [anchor, index] : [index, anchor]
    for (let i = from; i <= to; i++) next.add(keys[i]!)
    return next
  }
  if (next.has(key)) next.delete(key)
  else next.add(key)
  return next
}

/** Lines as text, one per line, oldest first — the order a reader expects of
 *  something pasted into a ticket. */
export function linesAsText(lines: readonly LogLine[]): string {
  return [...lines]
    .sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp))
    .map((line) => {
      const head = `${line.timestamp} ${line.level.toUpperCase().padEnd(5)} [${line.service}]`
      const trace = line.trace_id ? ` trace=${line.trace_id}` : ''
      return `${head} ${line.body}${trace}`
    })
    .join('\n')
}

export function linesAsJSON(lines: readonly LogLine[]): string {
  return JSON.stringify(
    [...lines].sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp)),
    null,
    2,
  )
}

/** Hands the browser a file. Nothing is sent anywhere: the blob is built from
 *  lines already on the page. */
export function download(name: string, content: string, type: string): void {
  const url = URL.createObjectURL(new Blob([content], { type }))
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = name
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

/** Splits a body around every case-insensitive occurrence of `term`, so the
 *  search the stream was filtered by can be seen in each line. */
export function highlight(body: string, term: string): { text: string; hit: boolean }[] {
  if (!term) return [{ text: body, hit: false }]
  const parts: { text: string; hit: boolean }[] = []
  const lower = body.toLowerCase()
  const needle = term.toLowerCase()
  let at = 0
  while (at < body.length) {
    const found = lower.indexOf(needle, at)
    if (found < 0) break
    if (found > at) parts.push({ text: body.slice(at, found), hit: false })
    parts.push({ text: body.slice(found, found + term.length), hit: true })
    at = found + term.length
  }
  if (at < body.length) parts.push({ text: body.slice(at), hit: false })
  return parts.length > 0 ? parts : [{ text: body, hit: false }]
}

/** The line a root-cause search starts from when several are selected: the
 *  earliest error, because the first failure is usually closer to the cause
 *  than everything it set off. */
export function rootCauseCandidate(lines: readonly LogLine[]): LogLine | null {
  if (lines.length === 0) return null
  const ordered = [...lines].sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp))
  return ordered.find((line) => line.severity >= 17) ?? ordered.find((line) => line.severity >= 13) ?? ordered[0]!
}
