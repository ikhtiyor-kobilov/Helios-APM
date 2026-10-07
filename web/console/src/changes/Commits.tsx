import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createRepository, deleteRepository, getCommits } from '../lib/api'
import type { CommitsResponse, RepoCommit, Repository, RepositoryProvider } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useT } from '../i18n/I18nProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useConfirm } from '../ui/Confirm'
import { SelectField } from '../ui/Field'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatRelative } from '../lib/format'
import { CommitDiff } from './CommitDiff'
import { parseRepoURL } from './repo'

/*
 * The code half of the change timeline.
 *
 * A deploy says a version went out; the commits say what was in it. A
 * repository is connected here by pasting its URL — and a token, when it is
 * private — and from then on every commit in the window is listed beside the
 * deploys, with its diff one click away. Nothing is cloned: the provider's API
 * is read on demand.
 */

const PROVIDERS: RepositoryProvider[] = ['github', 'gitlab', 'gitlab_self_managed']

export function Commits({
  service,
  repositories,
  onRepositoriesChanged,
}: {
  service: string
  repositories: Repository[] | null
  onRepositoriesChanged: () => void
}) {
  const t = useT()
  const { can } = useAuth()
  const mayWrite = can('services:write')
  const resolveWindow = useWindowResolver()
  const { range, refresh } = useQueryState()
  const [connecting, setConnecting] = useState(false)
  const [open, setOpen] = useState<string | null>(null)
  const confirm = useConfirm()

  const connected = repositories ?? []
  const commits = useResource<CommitsResponse | null>(
    (signal) =>
      connected.length === 0
        ? Promise.resolve(null)
        : getCommits({ ...resolveWindow(), ...(service ? { service } : {}) }, signal),
    [range.id, service, connected.length],
    refresh.ms > 0 ? Math.max(refresh.ms, 60_000) : 0,
  )

  const days = useMemo(() => groupByDay(commits.data?.commits ?? []), [commits.data])
  const failures = Object.entries(commits.data?.errors ?? {})

  const disconnect = async (repo: Repository) => {
    const ok = await confirm({
      title: t('commits.disconnect.confirm', { name: repo.name }),
      confirmLabel: t('commits.disconnect'),
      tone: 'danger',
    })
    if (!ok) return
    await deleteRepository(repo.id)
    onRepositoriesChanged()
  }

  return (
    <>
      <Panel
        title={t('commits.repos')}
        subtitle={t('commits.repos.hint')}
        actions={
          mayWrite && !connecting ? (
            <button type="button" className="button button-primary" onClick={() => setConnecting(true)}>
              {t('commits.connect')}
            </button>
          ) : undefined
        }
      >
        {connecting && (
          <ConnectForm
            onCancel={() => setConnecting(false)}
            onConnected={() => {
              setConnecting(false)
              onRepositoriesChanged()
            }}
          />
        )}
        {repositories === null ? (
          <Spinner label={t('commits.repos.loading')} />
        ) : connected.length === 0 ? (
          !connecting && <EmptyState title={t('commits.repos.empty.title')} hint={t('commits.repos.empty.hint')} />
        ) : (
          <ul className="repo-list">
            {connected.map((repo) => (
              <li key={repo.id} className="repo-item">
                <span className={`repo-provider repo-provider-${repo.provider}`}>{providerLabel(repo.provider)}</span>
                {safeHref(repo.url) ? (
                  <a href={safeHref(repo.url)} target="_blank" rel="noreferrer noopener" className="repo-name">
                    {repo.name}
                  </a>
                ) : (
                  <span className="repo-name">{repo.name}</span>
                )}
                <span className="commit-muted">{repo.default_branch}</span>
                {(repo.services ?? []).map((name) => (
                  <Pill key={name}>{name}</Pill>
                ))}
                {repo.has_token && <Pill title={t('commits.token.stored')}>{t('commits.private')}</Pill>}
                {mayWrite && (
                  <button type="button" className="repo-remove" onClick={() => void disconnect(repo)}>
                    {t('commits.disconnect')}
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Panel>

      {connected.length > 0 && (
        <Panel
          title={t('commits.title')}
          subtitle={t('commits.hint')}
          actions={<span className="commit-muted">{t('commits.count', { count: commits.data?.commits?.length ?? 0 })}</span>}
        >
          {failures.length > 0 && (
            <ul className="commit-failures">
              {failures.map(([name, message]) => (
                <li key={name}>
                  <strong>{name}</strong>: {message}
                </li>
              ))}
            </ul>
          )}
          {commits.error ? (
            <ErrorState error={commits.error} onRetry={commits.reload} />
          ) : commits.loading ? (
            <Spinner label={t('commits.loading')} />
          ) : days.length === 0 ? (
            <EmptyState title={t('commits.empty.title')} hint={t('commits.empty.hint')} />
          ) : (
            <ol className="commit-days">
              {days.map((day) => (
                <li key={day.label}>
                  <h3 className="timeline-date">{day.label}</h3>
                  <ol className="commit-list">
                    {day.commits.map((commit) => {
                      const key = `${commit.repository_id}:${commit.sha}`
                      return (
                        <CommitRow
                          key={key}
                          commit={commit}
                          open={open === key}
                          onToggle={() => setOpen(open === key ? null : key)}
                          showRepository={connected.length > 1}
                        />
                      )
                    })}
                  </ol>
                </li>
              ))}
            </ol>
          )}
        </Panel>
      )}
    </>
  )
}

function CommitRow({
  commit,
  open,
  onToggle,
  showRepository,
}: {
  commit: RepoCommit
  open: boolean
  onToggle: () => void
  showRepository: boolean
}) {
  const t = useT()
  return (
    <li className={open ? 'commit-row commit-row-open' : 'commit-row'}>
      <div className="commit-head">
        <span className="timeline-time num" title={commit.timestamp}>
          {formatClock(commit.timestamp)}
        </span>
        {safeHref(commit.avatar_url) ? (
          <img className="commit-avatar" src={commit.avatar_url} alt="" width={20} height={20} />
        ) : (
          <span className="commit-avatar commit-avatar-blank" aria-hidden="true">
            {commit.author.slice(0, 1).toUpperCase()}
          </span>
        )}
        <button type="button" className="commit-title" aria-expanded={open} onClick={onToggle}>
          {commit.title || commit.short_sha}
        </button>
        <span className="commit-meta">
          {commit.author} · {formatRelative(commit.timestamp)}
          {showRepository && commit.repository && <> · {commit.repository}</>}
        </span>
        {(commit.additions > 0 || commit.deletions > 0) && (
          <span className="commit-stat">
            <span className="commit-add">+{formatCount(commit.additions)}</span>{' '}
            <span className="commit-del">−{formatCount(commit.deletions)}</span>
          </span>
        )}
        {(commit.parents ?? 0) > 1 && <Pill>{t('commits.merge')}</Pill>}
        {safeHref(commit.web_url) ? (
          <a className="commit-sha num" href={safeHref(commit.web_url)} target="_blank" rel="noreferrer noopener">
            {commit.short_sha}
          </a>
        ) : (
          <code className="commit-sha">{commit.short_sha}</code>
        )}
      </div>
      {open && commit.repository_id !== undefined && (
        <CommitDiff repositoryId={commit.repository_id} sha={commit.sha} />
      )}
    </li>
  )
}

function ConnectForm({ onCancel, onConnected }: { onCancel: () => void; onConnected: () => void }) {
  const t = useT()
  const { services } = useQueryState()
  const [url, setUrl] = useState('')
  const [provider, setProvider] = useState<RepositoryProvider | ''>('')
  const [branch, setBranch] = useState('main')
  const [token, setToken] = useState('')
  const [serviceList, setServiceList] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const parsed = parseRepoURL(url)
  const effective = provider || parsed?.provider || 'github'
  const names = (services.data?.services ?? []).map((s) => s.name).sort()
  const picked = serviceList
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!parsed) {
      setError(t('commits.form.badUrl'))
      return
    }
    setBusy(true)
    setError(null)
    try {
      await createRepository({
        name: parsed.project,
        provider: effective,
        url: parsed.url,
        project_identifier: parsed.project,
        default_branch: branch.trim() || 'main',
        services: picked,
        ...(token.trim() ? { access_token: token.trim() } : {}),
      })
      onConnected()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('commits.form.failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="repo-form" onSubmit={(e) => void submit(e)}>
      <label className="repo-field repo-field-wide">
        <span>{t('commits.form.url')}</span>
        <input
          type="text"
          required
          value={url}
          placeholder="https://github.com/acme/orders"
          onChange={(e) => setUrl(e.target.value)}
        />
        {parsed && (
          <small className="commit-muted">
            {t('commits.form.detected', { provider: providerLabel(parsed.provider), project: parsed.project })}
          </small>
        )}
      </label>
      <SelectField
        layout="stacked"
        className="repo-field"
        label={t('commits.form.provider')}
        value={provider}
        onChange={(value) => setProvider(value as RepositoryProvider | '')}
        options={[
          { value: '', label: t('commits.form.provider.auto') },
          ...PROVIDERS.map((p) => ({ value: p, label: providerLabel(p) })),
        ]}
      />
      <label className="repo-field">
        <span>{t('commits.form.branch')}</span>
        <input type="text" value={branch} onChange={(e) => setBranch(e.target.value)} />
      </label>
      <label className="repo-field">
        <span>{t('commits.form.token')}</span>
        <input
          type="password"
          autoComplete="off"
          value={token}
          placeholder={t('commits.form.token.placeholder')}
          onChange={(e) => setToken(e.target.value)}
        />
        <small className="commit-muted">{t('commits.form.token.hint')}</small>
      </label>
      <label className="repo-field repo-field-wide">
        <span>{t('commits.form.services')}</span>
        <input
          type="text"
          value={serviceList}
          placeholder={names.slice(0, 2).join(', ') || 'checkout, payments'}
          onChange={(e) => setServiceList(e.target.value)}
        />
        <small className="commit-muted">{t('commits.form.services.hint')}</small>
      </label>
      {names.length > 0 && (
        <div className="repo-field-wide repo-service-picks">
          {names.map((name) => {
            const chosen = picked.includes(name)
            return (
              <button
                key={name}
                type="button"
                className="repo-pick"
                aria-pressed={chosen}
                onClick={() =>
                  setServiceList((chosen ? picked.filter((n) => n !== name) : [...picked, name]).join(', '))
                }
              >
                {chosen ? `✓ ${name}` : `+ ${name}`}
              </button>
            )
          })}
        </div>
      )}
      {error && (
        <p className="repo-error" role="alert">
          {error}
        </p>
      )}
      <div className="repo-actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {busy ? t('commits.form.checking') : t('commits.form.submit')}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          {t('commits.form.cancel')}
        </button>
      </div>
    </form>
  )
}

/** A link from a provider, kept only when it is http(s): anything else in an
 *  href — a javascript: URL above all — is refused rather than rendered. */
function safeHref(raw: string | undefined): string | undefined {
  return raw && /^https?:\/\//i.test(raw) ? raw : undefined
}

function providerLabel(provider: string): string {
  switch (provider) {
    case 'github':
      return 'GitHub'
    case 'gitlab':
      return 'GitLab'
    case 'gitlab_self_managed':
      return 'GitLab (self-hosted)'
    default:
      return provider
  }
}

function groupByDay(commits: RepoCommit[]): { label: string; commits: RepoCommit[] }[] {
  const days: { label: string; commits: RepoCommit[] }[] = []
  for (const commit of commits) {
    const date = new Date(commit.timestamp)
    const label = Number.isFinite(date.getTime())
      ? date.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' })
      : '—'
    const last = days[days.length - 1]
    if (last && last.label === label) last.commits.push(commit)
    else days.push({ label, commits: [commit] })
  }
  return days
}
