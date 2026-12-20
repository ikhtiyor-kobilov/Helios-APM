/*
 * CSV for a spreadsheet or a ticket: RFC 4180 quoting, CRLF line ends, and a
 * leading =, +, - or @ prefixed with ' so a spreadsheet does not run a cell
 * somebody typed (a service name, a log message) as a formula.
 */

export function csvCell(value: unknown): string {
  const text = value === undefined || value === null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value)
  const safe = /^[=+\-@]/.test(text) ? `'${text}` : text
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe
}

export function toCsv(rows: readonly (readonly unknown[])[]): string {
  return rows.map((row) => row.map(csvCell).join(',')).join('\r\n') + '\r\n'
}

/** Saves `text` as `<name>-<YYYY-MM-DD>.csv` through the browser's download. */
export function downloadCsv(name: string, text: string) {
  // The BOM makes Excel read UTF-8 (Uzbek and Russian names) instead of the
  // system code page; every other reader ignores it.
  const blob = new Blob(['\uFEFF', text], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `${name}-${new Date().toISOString().slice(0, 10)}.csv`
  link.click()
  URL.revokeObjectURL(url)
}
