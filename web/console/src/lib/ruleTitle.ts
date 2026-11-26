/*
 * A rule's name as the reader's language says it.
 *
 * The rules HELIOS provisions for every new service are stored with English
 * names (internal/provision), so an uz or ru console listed "Error rate above
 * 5%" beside translated everything else. They are keyed by that exact text, as
 * playbook steps are: a name somebody edited is theirs and is shown as written.
 * The keys are listed one by one so the catalogue coverage test sees them.
 */

export const AUTOMATIC_RULE_NAMES: Record<string, string> = {
  'No telemetry': 'rules.auto.heartbeat',
  'Error rate above 5%': 'rules.auto.errorRate',
  'Latency above baseline': 'rules.auto.latency',
}

export function ruleTitle(t: (key: string) => string, name: string): string {
  const key = AUTOMATIC_RULE_NAMES[name]
  return key ? t(key) : name
}
