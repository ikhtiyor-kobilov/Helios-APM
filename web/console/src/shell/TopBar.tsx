import { Link, useLocation } from 'react-router'

import { useQueryState } from '../state/query'
import { RANGE_PRESETS, REFRESH_OPTIONS } from '../lib/timeRange'
import { formatClock } from '../lib/format'

export function TopBar() {
  const { search } = useLocation()
  const {
    range,
    env,
    refresh,
    setRangeId,
    setEnv,
    setRefreshId,
    environments,
    services,
    health,
  } = useQueryState()

  const version = health.data?.version
  const reachable = health.error === null

  return (
    <header className="topbar">
      <Link className="brand" to={{ pathname: '/', search }} aria-label="HELIOS home">
        <span className="brand-mark" aria-hidden="true" />
        <span className="brand-name">HELIOS</span>
      </Link>

      <div className="topbar-controls">
        <label className="control">
          <span className="control-label">Environment</span>
          <select
            className="select"
            value={env}
            onChange={(event) => setEnv(event.target.value)}
            disabled={environments.length === 0}
          >
            <option value="">All</option>
            {environments.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        </label>

        <label className="control">
          <span className="control-label">Window</span>
          <select
            className="select"
            value={range.id}
            onChange={(event) => setRangeId(event.target.value)}
          >
            {RANGE_PRESETS.map((preset) => (
              <option key={preset.id} value={preset.id}>
                {preset.label}
              </option>
            ))}
          </select>
        </label>

        <label className="control">
          <span className="control-label">Refresh</span>
          <select
            className="select"
            value={refresh.id}
            onChange={(event) => setRefreshId(event.target.value)}
          >
            {REFRESH_OPTIONS.map((option) => (
              <option key={option.id} value={option.id}>
                {option.label}
              </option>
            ))}
          </select>
        </label>

        <button
          type="button"
          className="button"
          onClick={services.reload}
          disabled={services.refreshing}
        >
          {services.refreshing ? 'Refreshing…' : 'Refresh now'}
        </button>
      </div>

      <div className="topbar-status">
        {services.updatedAt && (
          <span className="topbar-updated num" title="Time of the last successful load">
            {formatClock(services.updatedAt)}
          </span>
        )}
        <span
          className={reachable ? 'api-dot api-ok' : 'api-dot api-down'}
          title={reachable ? `API reachable${version ? ` — ${version}` : ''}` : 'API unreachable'}
          role="img"
          aria-label={reachable ? 'API reachable' : 'API unreachable'}
        />
        {version && <span className="topbar-version">{version}</span>}
      </div>
    </header>
  )
}
