import { useCallback, useEffect, useState } from 'react'

import {
  ApiError,
  createRepository,
  deleteRepository,
  getRepositories,
  indexRepository,
  isQueuedRun,
} from '../../lib/api'
import type { Repository, RepositoryProvider } from '../../lib/api'
import { useAuth } from '../../auth/AuthProvider'
import { formatCount, formatRelative } from '../../lib/format'
import './admin.css'
import '../../code/code.css'

/*
 * The repositories a service is built from.
 *
 * There is no token field on this form, and there is none in the API either:
 * what is stored is the *name* of a secret the server resolves from its own
 * environment at use time. An admin screen that accepted a personal access
 * token would put one in a browser, in a request log and in a database dump,
 * and the platform has no need to hold one to do its job.
 *
 * Indexing is a button rather than a schedule, but not a button that holds the
 * browser open: the server queues the run and this screen follows it through
 * the repository's own status, because a full run of a large repository is
 * minutes and no proxy in between will wait that long.
 */

/** How often the list is re-read while a run is in flight. Five seconds is
 *  slower than a spinner and fast enough that a run of a small repository does
 *  not look stuck. */
const POLL_MS = 5000

const PROVIDERS: RepositoryProvider[] = ['github', 'gitlab', 'bitbucket', 'local']

const EMPTY = {
  name: '',
  provider: 'github' as RepositoryProvider,
  url: '',
  project_identifier: '',
  default_branch: 'main',
  local_path: '',
  services: '',
  auth_secret_ref: '',
}

export function Repositories() {
  const { can } = useAuth()
  const mayWrite = can('services:write')

  const [repositories, setRepositories] = useState<Repository[]>([])
  const [draft, setDraft] = useState(EMPTY)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState<number | 'new' | null>(null)
  const [note, setNote] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      const response = await getRepositories()
      setRepositories(response.repositories ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The repositories could not be read.')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // While anything is indexing, the list re-reads itself. The status comes
  // from the server rather than from what this screen last asked for, so a run
  // somebody else started is followed too.
  useEffect(() => {
    if (!repositories.some((repo) => repo.status === 'indexing')) return
    const timer = window.setTimeout(() => {
      void load()
    }, POLL_MS)
    return () => window.clearTimeout(timer)
  }, [repositories, load])

  async function connect(event: React.FormEvent) {
    event.preventDefault()
    setBusy('new')
    try {
      await createRepository({
        ...draft,
        services: draft.services
          .split(',')
          .map((name) => name.trim())
          .filter(Boolean),
      })
      setDraft(EMPTY)
      setNote('Connected. Nothing is indexed until you run one.')
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The repository could not be connected.')
    } finally {
      setBusy(null)
    }
  }

  async function runIndex(repo: Repository, mode: 'full' | 'incremental') {
    setBusy(repo.id)
    setNote(null)
    try {
      const result = await indexRepository(repo.id, mode)
      if (isQueuedRun(result)) {
        setNote(
          result.status === 'already_queued'
            ? `${repo.name} is already being indexed.`
            : `${repo.name}: indexing queued. This list follows it.`,
        )
      } else {
        setNote(
          `${repo.name}: ${formatCount(result.files_indexed)} files, ` +
            `${formatCount(result.symbols)} symbols, ${formatCount(result.findings)} findings at ${result.commit.slice(0, 8)}.`,
        )
      }
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The index run failed.')
    } finally {
      setBusy(null)
    }
  }

  async function disconnect(repo: Repository) {
    setBusy(repo.id)
    try {
      await deleteRepository(repo.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The repository could not be removed.')
    } finally {
      setBusy(null)
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        A repository maps a service to source. Credentials are never stored
        here: give the <em>name</em> of an environment variable the server can
        read, and the token stays on the server.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}
      {note && <p className="admin-note">{note}</p>}

      {repositories.length === 0 ? (
        <p className="admin-empty">No repository is connected yet.</p>
      ) : (
        <div className="repos">
          {repositories.map((repo) => (
            <div className="repos__row" key={repo.id}>
              <div>
                <div className="repos__name">
                  {repo.name}{' '}
                  <span className={`repos__status repos__status--${repo.status}`}>{repo.status}</span>
                </div>
                <div className="repos__detail">
                  {repo.url} · {repo.default_branch} · {(repo.services ?? []).join(', ') || 'no service'}
                </div>
                <div className="repos__detail">
                  {repo.indexed_commit
                    ? `indexed ${repo.indexed_commit.slice(0, 8)}${
                        repo.indexed_at ? ` ${formatRelative(repo.indexed_at)}` : ''
                      }`
                    : 'never indexed'}
                  {repo.last_error ? ` · ${repo.last_error}` : ''}
                </div>
              </div>
              {mayWrite && (
                <div className="repos__actions">
                  <button
                    type="button"
                    className="button"
                    disabled={busy === repo.id}
                    onClick={() => void runIndex(repo, 'incremental')}
                  >
                    {busy === repo.id ? 'Indexing…' : 'Index'}
                  </button>
                  <button
                    type="button"
                    className="button"
                    disabled={busy === repo.id}
                    onClick={() => void runIndex(repo, 'full')}
                  >
                    Full re-index
                  </button>
                  <button
                    type="button"
                    className="button"
                    disabled={busy === repo.id}
                    onClick={() => void disconnect(repo)}
                  >
                    Disconnect
                  </button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {mayWrite && (
        <form className="admin-form" onSubmit={connect}>
          <h3>Connect a repository</h3>
          <label>
            <span>Name</span>
            <input
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
              required
            />
          </label>
          <label>
            <span>Provider</span>
            <select
              value={draft.provider}
              onChange={(e) => setDraft({ ...draft, provider: e.target.value as RepositoryProvider })}
            >
              {PROVIDERS.map((provider) => (
                <option key={provider} value={provider}>
                  {provider}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span>URL</span>
            <input
              value={draft.url}
              onChange={(e) => setDraft({ ...draft, url: e.target.value })}
              placeholder="https://github.com/acme/orders"
              required
            />
          </label>
          <label>
            <span>Project</span>
            <input
              value={draft.project_identifier}
              onChange={(e) => setDraft({ ...draft, project_identifier: e.target.value })}
              placeholder="acme/orders"
            />
          </label>
          <label>
            <span>Default branch</span>
            <input
              value={draft.default_branch}
              onChange={(e) => setDraft({ ...draft, default_branch: e.target.value })}
            />
          </label>
          <label>
            <span>Local clone path</span>
            <input
              value={draft.local_path}
              onChange={(e) => setDraft({ ...draft, local_path: e.target.value })}
              placeholder="/srv/repos/orders"
              required
            />
          </label>
          <label>
            <span>Services</span>
            <input
              value={draft.services}
              onChange={(e) => setDraft({ ...draft, services: e.target.value })}
              placeholder="orders-api, orders-worker"
            />
          </label>
          <label>
            <span>Auth secret name</span>
            <input
              value={draft.auth_secret_ref}
              onChange={(e) => setDraft({ ...draft, auth_secret_ref: e.target.value })}
              placeholder="HELIOS_REPO_TOKEN_ORDERS"
            />
          </label>
          <button type="submit" className="button button-primary" disabled={busy === 'new'}>
            {busy === 'new' ? 'Connecting…' : 'Connect'}
          </button>
        </form>
      )}
    </div>
  )
}
