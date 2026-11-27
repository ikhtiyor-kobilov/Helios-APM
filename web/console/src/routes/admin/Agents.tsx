import { Fragment, useEffect, useState } from 'react'

import { ApiError, getAgent, getAgents } from '../../lib/api'
import type { Agent } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { useT } from '../../i18n/I18nProvider'
import { ListEmpty } from './ListEmpty'
import './admin.css'

/*
 * The agents that report over OpAMP: what each says it is, where it runs, how
 * it says it is doing and the configuration it runs.
 *
 * Every cell is the agent's own report. Nothing here is a judgement HELIOS
 * made: a health the agent never sent is "not reported", not "healthy", and an
 * agent that stopped reporting is shown with the time of its last report
 * rather than declared down — over HTTP an agent that stops says nothing.
 */

/** An agent polls every 30 s by default; past five minutes without a report
 *  the row says how long it has been quiet. */
const QUIET_AFTER_MS = 5 * 60 * 1000

export function Agents() {
  const t = useT()
  const [agents, setAgents] = useState<Agent[]>([])
  const [now, setNow] = useState<Date>(new Date())
  const [error, setError] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [open, setOpen] = useState<string | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    getAgents(controller.signal)
      .then((response) => {
        setAgents(response.agents ?? [])
        setNow(new Date(response.now))
        setError(null)
        setLoaded(true)
      })
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : t('agents.error'))
        setLoaded(true)
      })
    return () => controller.abort()
  }, [])

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('agents.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {agents.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('agents.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('agents.column.agent')}</th>
                <th scope="col">{t('agents.column.host')}</th>
                <th scope="col">{t('agents.column.health')}</th>
                <th scope="col">{t('agents.column.lastReport')}</th>
                <th scope="col">
                  <span className="sr-only">{t('agents.details')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {agents.map((agent) => (
                <Fragment key={agent.instance_uid}>
                  <tr>
                    <td>
                      {agent.identifying['service.name'] || agent.instance_uid}
                      {agent.identifying['service.version'] && (
                        <span className="cell-sub"> {agent.identifying['service.version']}</span>
                      )}
                    </td>
                    <td>{agent.non_identifying['host.name'] || t('agents.notReported')}</td>
                    <td>
                      <Health agent={agent} />
                    </td>
                    <td>
                      <LastReport agent={agent} now={now} />
                    </td>
                    <td className="admin-actions">
                      <button
                        type="button"
                        className="button"
                        aria-expanded={open === agent.instance_uid}
                        onClick={() => setOpen(open === agent.instance_uid ? null : agent.instance_uid)}
                      >
                        {t('agents.details')}
                      </button>
                    </td>
                  </tr>
                  {open === agent.instance_uid && (
                    <tr>
                      <td colSpan={5}>
                        <AgentDetail agent={agent} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

function Health({ agent }: { agent: Agent }) {
  const t = useT()
  if (agent.healthy === undefined) return <span className="admin-faint">{t('agents.notReported')}</span>
  const failing = Object.values(agent.components ?? {}).filter((component) => !component.healthy).length
  return (
    <span>
      <span className={agent.healthy ? 'user-state is-active' : 'user-state'}>
        {agent.healthy ? t('agents.healthy') : t('agents.unhealthy')}
      </span>
      {failing > 0 && <span className="cell-sub"> {t('agents.failingComponents', { count: failing })}</span>}
    </span>
  )
}

function LastReport({ agent, now }: { agent: Agent; now: Date }) {
  const t = useT()
  if (agent.disconnected_at) return <span>{t('agents.disconnected', { ago: formatRelative(agent.disconnected_at, now) })}</span>
  const quiet = now.getTime() - Date.parse(agent.last_seen_at) > QUIET_AFTER_MS
  return (
    <span className={quiet ? 'admin-warn' : undefined} title={agent.last_seen_at}>
      {quiet
        ? t('agents.quiet', { ago: formatRelative(agent.last_seen_at, now) })
        : formatRelative(agent.last_seen_at, now)}
    </span>
  )
}

function AgentDetail({ agent }: { agent: Agent }) {
  const t = useT()
  const [config, setConfig] = useState<string | null | undefined>(undefined)

  useEffect(() => {
    const controller = new AbortController()
    getAgent(agent.instance_uid, controller.signal)
      .then((full) => setConfig(full.effective_config ?? null))
      .catch(() => {
        if (!controller.signal.aborted) setConfig(null)
      })
    return () => controller.abort()
  }, [agent.instance_uid])

  const attributes = { ...agent.identifying, ...agent.non_identifying }
  const components = Object.entries(agent.components ?? {}).sort(
    ([a, x], [b, y]) => Number(x.healthy) - Number(y.healthy) || a.localeCompare(b),
  )

  return (
    <div className="agent-detail">
      <dl className="agent-attributes">
        {Object.entries(attributes)
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([key, value]) => (
            <Fragment key={key}>
              <dt>
                <code>{key}</code>
              </dt>
              <dd>{value}</dd>
            </Fragment>
          ))}
        <dt>{t('agents.capabilities')}</dt>
        <dd>{agent.capabilities.length > 0 ? agent.capabilities.join(', ') : t('agents.notReported')}</dd>
        {agent.last_error && (
          <>
            <dt>{t('agents.lastError')}</dt>
            <dd>{agent.last_error}</dd>
          </>
        )}
      </dl>

      {components.length > 0 && (
        <table className="admin-table agent-components">
          <caption>{t('agents.components')}</caption>
          <tbody>
            {components.map(([name, component]) => (
              <tr key={name}>
                <td>
                  <code>{name}</code>
                </td>
                <td>{component.healthy ? t('agents.healthy') : t('agents.unhealthy')}</td>
                <td>{component.last_error || component.status || ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h3 className="admin-subhead">{t('agents.config')}</h3>
      {config === undefined ? (
        <p className="admin-faint">{t('agents.config.loading')}</p>
      ) : config ? (
        <>
          <p className="admin-faint">{t('agents.config.redacted')}</p>
          <pre className="agent-config">{config}</pre>
        </>
      ) : (
        <p className="admin-faint">{t('agents.config.none')}</p>
      )}
    </div>
  )
}
