import { PageHeader, Pill } from '../ui/primitives'
import { NameSearch } from '../ui/NameSearch'
import { useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { BackendsSection } from './BackendsSection'
import './routes.css'

/*
 * Remote services: everything the selected application calls but does not
 * run — databases, caches, brokers, outside APIs — on a page of its own.
 *
 * The same section the databases page ends with, not a second
 * implementation: measured from the callers' client spans, because a thing
 * that sends no telemetry can be measured no other way, and named only from
 * peer.service, db.system or messaging.system (never from a bare hostname).
 */
export function RemoteServices() {
  const t = useT()
  const { range, env } = useQueryState()
  return (
    <>
      <PageHeader
        title={t('remote.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
          </>
        }
        actions={<NameSearch />}
      />
      <BackendsSection />
    </>
  )
}
