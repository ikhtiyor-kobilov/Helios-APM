import { Fragment, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  AGENT_INTERVALS,
  AGENT_LOG_LEVELS,
  ApiError,
  acceptsRemoteConfig,
  getAgent,
  getAgents,
  putAgentConfig,
} from '../../lib/api'
import type { Agent, AgentSettings } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { useT } from '../../i18n/I18nProvider'
import { SelectField } from '../../ui/Field'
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

/** While the agent has not said it applied what was sent, the detail reads
 *  the agent again at this pace: it reports every 30 s. */
const PENDING_POLL_MS = 10_000

function AgentDetail({ agent }: { agent: Agent }) {
  const t = useT()
  const [full, setFull] = useState<Agent | null | undefined>(undefined)
  const config = full === undefined ? undefined : (full?.effective_config ?? null)
  const pending = full ? remoteState(full) === 'pending' || remoteState(full) === 'applying' : false

  useEffect(() => {
    const controller = new AbortController()
    getAgent(agent.instance_uid, controller.signal)
      .then(setFull)
      .catch(() => {
        if (!controller.signal.aborted) setFull(null)
      })
    return () => controller.abort()
  }, [agent.instance_uid])

  useEffect(() => {
    if (!pending) return
    const controller = new AbortController()
    const timer = window.setInterval(() => {
      getAgent(agent.instance_uid, controller.signal)
        .then(setFull)
        .catch(() => undefined)
    }, PENDING_POLL_MS)
    return () => {
      window.clearInterval(timer)
      controller.abort()
    }
  }, [agent.instance_uid, pending])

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

      {full && <RemoteSettings agent={full} onSaved={setFull} />}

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

type RemoteState = 'none' | 'pending' | 'applying' | 'applied' | 'failed'

/** Where the remote configuration stands, by the agent's own word: what was
 *  set, and whether the agent reported working on that same hash. */
function remoteState(agent: Agent): RemoteState {
  const set = agent.remote_config
  if (!set) return 'none'
  if (agent.remote_config_failed_hash === set.hash) return 'failed'
  if (agent.remote_config_hash !== set.hash) return 'pending'
  if (agent.remote_config_status === 'applied') return 'applied'
  return 'applying'
}

function RemoteSettings({ agent, onSaved }: { agent: Agent; onSaved: (agent: Agent) => void }) {
  const t = useT()
  const [settings, setSettings] = useState<AgentSettings>(agent.remote_config?.settings ?? {})
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  if (!acceptsRemoteConfig(agent)) {
    return (
      <>
        <h3 className="admin-subhead">{t('agents.remote')}</h3>
        <p className="admin-faint">{t('agents.remote.unsupported')}</p>
      </>
    )
  }

  const runs = agent.effective_config ?? ''
  const fields: { key: keyof AgentSettings; label: string; values: readonly string[]; shown: boolean }[] = [
    { key: 'container_interval', label: t('agents.remote.containerInterval'), values: AGENT_INTERVALS, shown: runs.includes('docker_stats') },
    { key: 'host_interval', label: t('agents.remote.hostInterval'), values: AGENT_INTERVALS, shown: runs.includes('hostmetrics') },
    { key: 'log_level', label: t('agents.remote.logLevel'), values: AGENT_LOG_LEVELS, shown: true },
  ]

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSaving(true)
    setError(null)
    try {
      onSaved(await putAgentConfig(agent.instance_uid, settings))
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('agents.error'))
    } finally {
      setSaving(false)
    }
  }

  const state = remoteState(agent)
  return (
    <>
      <h3 className="admin-subhead">{t('agents.remote')}</h3>
      <form data-guard className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
        {fields
          .filter((field) => field.shown)
          .map((field) => (
            <SelectField
              key={field.key}
              layout="stacked"
              label={field.label}
              value={settings[field.key] ?? ''}
              onChange={(value) => {
                setSettings((current) => {
                  const next = { ...current }
                  if (value) next[field.key] = value
                  else delete next[field.key]
                  return next
                })
              }}
              options={[
                { value: '', label: t('agents.remote.fileValue') },
                ...field.values.map((value) => ({ value, label: value })),
              ]}
            />
          ))}
        <button type="submit" className="button" disabled={saving}>
          {saving ? t('agents.remote.saving') : t('agents.remote.save')}
        </button>
      </form>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      <RemoteStatus agent={agent} state={state} />
    </>
  )
}

function RemoteStatus({ agent, state }: { agent: Agent; state: RemoteState }) {
  const t = useT()
  switch (state) {
    case 'none':
      return <p className="admin-faint">{t('agents.remote.none')}</p>
    case 'pending':
      return <p className="admin-faint" role="status">{t('agents.remote.pending')}</p>
    case 'applying':
      return <p className="admin-faint" role="status">{t('agents.remote.applying')}</p>
    case 'applied':
      return (
        <p className="admin-faint" role="status">
          {t('agents.remote.applied', {
            who: agent.remote_config?.updated_by || t('agents.notReported'),
            when: formatRelative(agent.remote_config!.updated_at),
          })}
        </p>
      )
    case 'failed':
      return (
        <div role="alert">
          <p className="admin-error">{t('agents.remote.failed')}</p>
          <pre className="agent-config">{agent.remote_config_error || t('agents.notReported')}</pre>
        </div>
      )
  }
}
