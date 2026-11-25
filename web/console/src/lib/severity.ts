/*
 * A severity as the reader's language names it.
 *
 * Severities reach the console as API values — `warning`, `medium` — and a
 * badge that prints the value shows English on every locale. The keys are
 * listed one by one so the catalogue coverage test sees each of them.
 */

const KEYS: Record<string, string> = {
  none: 'severity.none',
  info: 'severity.info',
  low: 'severity.low',
  medium: 'severity.medium',
  warning: 'severity.warning',
  high: 'severity.high',
  critical: 'severity.critical',
}

/** The label for a severity; a value the console does not know is shown as sent. */
export function severityLabel(t: (key: string) => string, severity: string): string {
  const key = KEYS[severity]
  return key ? t(key) : severity
}
