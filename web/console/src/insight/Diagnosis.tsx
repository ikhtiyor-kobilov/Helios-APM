import { getServiceExplanation, getServicePlaybooks } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { Spinner } from '../ui/primitives'
import { usePlaybookText, useSay } from '../i18n/phrase'
import { ErrorLocation } from '../analysis/ErrorLocation'

/*
 * "Why is it red": the explanation and the matching playbook for one
 * service, under its numbers on the map — and where exactly: the line of
 * code the dominant error is thrown from, the node and the request that stand
 * out.
 *
 * Asked only for a node that is not healthy. The explanation runs the
 * root-cause search, which is the most expensive read in the console, and on
 * a healthy node it has nothing to say; a quiet node is not asked at all.
 *
 * Either half failing costs only that half: the playbook is useful without
 * the explanation and the other way round, and an incident is exactly when
 * one of the stores behind them might be struggling.
 */

const MAX_REASONS = 4
const MAX_STEPS = 3
const MAX_HOTSPOTS = 2

export function Diagnosis({ service }: { service: string }) {
  const t = useT()
  const say = useSay()
  const pb = usePlaybookText()
  const resolveWindow = useWindowResolver()
  const { range, env } = useQueryState()

  const explanation = useResource((signal) => getServiceExplanation(service, resolveWindow(), signal), [service, range.id, env])
  const playbooks = useResource((signal) => getServicePlaybooks(service, resolveWindow(), signal), [service, range.id, env])

  if (explanation.loading && playbooks.loading) return <Spinner label={t('map.why.loading')} />

  // An explanation with nothing in it is no explanation.
  const why = explanation.data?.summary ? explanation.data : null
  const book = playbooks.data?.playbooks?.[0]
  if (!why && !book) return <p className="cell-sub">{t('map.why.none')}</p>

  return (
    <div className="diagnosis">
      {why && (
        <>
          <p className="diagnosis-summary">{say(why.summary_phrase, why.summary)}</p>
          {why.candidate && (
            <p className="diagnosis-cause">
              <span className="diagnosis-label">{t('map.why.cause')}</span>
              <strong>{why.candidate.component}</strong>
              <span className="cell-sub">{t('answer.why.evidence', { score: why.candidate.score.toFixed(0) })}</span>
            </p>
          )}
          {(why.reasons?.length ?? 0) > 0 && (
            <ul className="diagnosis-reasons">
              {why.reasons!.slice(0, MAX_REASONS).map((reason, index) => (
                <li key={reason}>{say(why.reason_phrases?.[index], reason)}</li>
              ))}
            </ul>
          )}
          {why.issue?.location && (
            <p className="diagnosis-cause">
              <span className="diagnosis-label">{t('answer.code')}</span>
              <ErrorLocation failure={{ location: why.issue.location, in_library: why.issue.in_library }} />
            </p>
          )}
          {(why.hotspots ?? []).slice(0, MAX_HOTSPOTS).map((hotspot) => (
            <p key={`${hotspot.kind}-${hotspot.name}`} className="diagnosis-cause">
              <span className="diagnosis-label">{t(hotspot.kind === 'instance' ? 'answer.node' : 'answer.request')}</span>
              {say(hotspot.summary_phrase, hotspot.summary)}
            </p>
          ))}
        </>
      )}
      {book && (
        <div className="diagnosis-book">
          <p>
            <span className="diagnosis-label">{t('map.why.playbook')}</span>
            <strong>{pb(book.id, book.title)}</strong>
          </p>
          <ol>
            {(book.diagnostics ?? []).slice(0, MAX_STEPS).map((step) => (
              <li key={step.order}>{pb(book.id, step.action)}</li>
            ))}
          </ol>
        </div>
      )}
    </div>
  )
}
