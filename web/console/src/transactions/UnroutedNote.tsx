import type { BusinessTransaction } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { CodeBlock } from '../ui/CodeBlock'

/*
 * A transaction named only `GET` is every GET that service answers, stirred
 * together: a slow search and a fast health check are one row, and nothing on the
 * page can tell them apart. The instrumentation did not send a route, so this is
 * the application's to fix, and the console says so instead of taking the name.
 */

const BARE_VERB = /^(?:HTTP\s+)?(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)$/i

export function unrouted(rows: readonly BusinessTransaction[]): { services: string[]; names: string[] } {
  const bare = rows.filter((row) => BARE_VERB.test(row.name.trim()))
  return {
    services: [...new Set(bare.map((row) => row.service))].sort(),
    names: [...new Set(bare.map((row) => row.name.trim()))].sort(),
  }
}

const NODE_FIX = `// tracing.js: the framework's instrumentation is what knows the route.
const { HttpInstrumentation } = require('@opentelemetry/instrumentation-http')
const { ExpressInstrumentation } = require('@opentelemetry/instrumentation-express')

registerInstrumentations({
  instrumentations: [new HttpInstrumentation(), new ExpressInstrumentation()],
})`

export function UnroutedNote({ rows }: { rows: readonly BusinessTransaction[] }) {
  const t = useT()
  const { services, names } = unrouted(rows)
  if (services.length === 0) return null
  return (
    <div className="tx-unrouted" role="note">
      <strong>{t('txs.unrouted.title', { services: services.join(', '), names: names.join(', ') })}</strong>
      <p>{t('txs.unrouted.why')}</p>
      <p>{t('txs.unrouted.fix')}</p>
      <details>
        <summary>{t('txs.unrouted.node')}</summary>
        <CodeBlock text={NODE_FIX} />
      </details>
    </div>
  )
}
