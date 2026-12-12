import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'

import {
  ApiError,
  getRegistry,
  purgeService,
  restoreService,
  retireService,
  updateRegistryEntry,
} from '../../lib/api'
import type { RegistryEntry } from '../../lib/api'
import { useAuth } from '../../auth/AuthProvider'
import { useDialog } from '../../ui/useDialog'
import { useToast } from '../../ui/Toast'
import { useConfirm } from '../../ui/Confirm'
import { Select } from '../../ui/Select'
import { NameSearch, useFilteredPage } from '../../ui/NameSearch'
import { Pager, isPageParam } from '../../ui/Pager'
import { formatClock, formatRelative } from '../../lib/format'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useI18n, useT } from '../../i18n/I18nProvider'

/*
 * The service registry: what telemetry discovered, paired with what a person
 * knows about it, and the one screen where a service's presence in this console
 * is decided rather than observed.
 *
 * Every descriptive field is saved on blur rather than behind a form button.
 * The reason is the moment this screen is used — somebody is filling in an
 * owner and a runbook for twenty services, and twenty round trips through a
 * modal is how a registry stays empty.
 *
 * The lifecycle is the opposite: deliberate, and two steps. Retiring hides a
 * service and can be undone from this table, so it is one click. Purging
 * deletes every signal the service ever sent, so it is behind a dialog that
 * wants the name typed — and the API refuses it anyway unless the service is
 * already retired, which means the console cannot offer a shortcut past it even
 * by accident.
 *
 * It is also where a host's stray containers get cleaned up, and that is a job
 * of finding: a name to filter by, the services filed nowhere, the ones silent
 * longest, and pages rather than a scroll. Retiring can take everything the
 * filter left; purging stays one service at a time, because the typed name is
 * the point of it.
 */

const TIERS = [0, 1, 2, 3, 4, 5]

const PER_PAGE = 25
const BULK_AT_ONCE = 8

const LIFECYCLES = ['active', 'retired', 'all'] as const
type Lifecycle = (typeof LIFECYCLES)[number]

const ORDERS = ['recent', 'stale', 'name'] as const
type Order = (typeof ORDERS)[number]

function readLifecycle(value: string | null): Lifecycle {
  return LIFECYCLES.find((choice) => choice === value) ?? 'active'
}

function readOrder(value: string | null): Order {
  return ORDERS.find((choice) => choice === value) ?? 'recent'
}

/** Filed nowhere: neither telemetry nor a person named an application for it. */
function isUnfiled(entry: RegistryEntry): boolean {
  return !entry.application && !entry.namespace
}

function namesOf(entry: RegistryEntry): (string | undefined)[] {
  return [entry.service, entry.display_name, entry.application, entry.namespace, entry.team]
}

/** `recent` is the API's own order, most recently seen first. */
function sortEntries(entries: RegistryEntry[], order: Order): RegistryEntry[] {
  if (order === 'recent') return entries
  return [...entries].sort((a, b) =>
    order === 'name'
      ? a.service.localeCompare(b.service) || a.environment.localeCompare(b.environment)
      : Date.parse(a.last_seen_at) - Date.parse(b.last_seen_at),
  )
}

/** How recently a retired service must have been seen to count as still
 *  sending. Retiring does not stop ingestion, and a row that says "retired"
 *  next to traffic that is still arriving is the thing an operator needs to
 *  know about — usually it means the collector was never turned off. */
const STILL_SENDING_MS = 15 * 60 * 1000

function stillSending(entry: RegistryEntry): boolean {
  if (!entry.retired_at) return false
  const seen = Date.parse(entry.last_seen_at)
  return Number.isFinite(seen) && Date.now() - seen < STILL_SENDING_MS
}

export function Registry() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const mayEdit = can('services:write')
  const mayPurge = can('services:purge')

  const [entries, setEntries] = useState<RegistryEntry[]>([])
  const [loaded, setLoaded] = useState(false)
  const [params, setParams] = useSearchParams()
  const lifecycle = readLifecycle(params.get('lifecycle'))
  const order = readOrder(params.get('order'))
  const unfiled = params.get('unfiled') === '1'
  const [picked, setPicked] = useState<ReadonlySet<number>>(new Set())
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const confirm = useConfirm()
  /* `error` is the table's own: a registry that could not be read has nothing
     to show, so it says so where the rows would have been. What an action did
     — retired, restored, purged, or refused — is a message about a row in a
     table twenty rows long, and goes to the corner instead. */
  const [error, setError] = useState<string | null>(null)
  const [purging, setPurging] = useState<RegistryEntry | null>(null)

  // Everything, retired included, and narrowed here: the tabs carry counts, and
  // a retired row must be one click away for the purge that follows retiring.
  const load = useCallback(async () => {
    try {
      const response = await getRegistry({ includeRetired: true })
      setEntries(response.services ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.registry'))
    } finally {
      setLoaded(true)
    }
  }, [t])

  useEffect(() => {
    void load()
  }, [load])

  /** One view setting in the URL. A new view is a new list, so it starts on its
   *  first page, as a new name filter does. */
  const setView = useCallback(
    (key: string, value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set(key, value)
          else next.delete(key)
          for (const name of [...next.keys()]) if (isPageParam(name)) next.delete(name)
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  const active = entries.filter((entry) => !entry.retired_at)
  const counts = { active: active.length, retired: entries.length - active.length, all: entries.length }

  const inView = sortEntries(
    entries.filter(
      (entry) =>
        (lifecycle === 'all' || (lifecycle === 'retired') === Boolean(entry.retired_at)) &&
        (!unfiled || isUnfiled(entry)),
    ),
    order,
  )
  const { query, filtered, shown, page } = useFilteredPage(inView, namesOf, PER_PAGE)

  // Only what is still on the list counts as chosen: a service ticked before
  // the filter changed must not be retired by a button the reader can no longer
  // connect it to.
  const selected = filtered.filter((entry) => picked.has(entry.id))
  const allSelected = filtered.length > 0 && selected.length === filtered.length

  function toggle(entry: RegistryEntry) {
    setPicked((current) => {
      const next = new Set(current)
      if (next.has(entry.id)) next.delete(entry.id)
      else next.add(entry.id)
      return next
    })
  }

  async function save(entry: RegistryEntry, patch: Partial<RegistryEntry>) {
    setEntries((current) =>
      current.map((row) => (row.id === entry.id ? { ...row, ...patch } : row)),
    )
    try {
      await updateRegistryEntry(entry.service, { environment: entry.environment, ...patch })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.save'))
      await load()
    }
  }

  async function setRetired(entry: RegistryEntry, retired: boolean) {
    try {
      const call = retired ? retireService : restoreService
      await call(entry.service, entry.environment)
      // Retiring is reversible, so it is undone from its toast rather than
      // asked about first; purging, which is not, still asks for the name.
      const back = retired ? restoreService : retireService
      toast.ok(t(retired ? 'registry.retired' : 'registry.restored', { service: entry.service }), {
        label: t('common.undo'),
        run: () => void back(entry.service, entry.environment).then(load, () => toast.error(t('admin.error.save'))),
      })
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.save'))
    }
  }

  async function setRetiredMany(rows: RegistryEntry[], retired: boolean) {
    if (
      retired &&
      !(await confirm({
        title: tn('registry.bulk.retireTitle', rows.length),
        body: t('registry.bulk.retireBody'),
        confirmLabel: t('registry.bulk.retire'),
      }))
    ) {
      return
    }
    setBusy(true)
    const call = retired ? retireService : restoreService
    let failed = 0
    // A few at a time: a hundred writes at once is how a cleanup becomes the
    // reason the API is slow.
    for (let at = 0; at < rows.length; at += BULK_AT_ONCE) {
      const results = await Promise.allSettled(
        rows.slice(at, at + BULK_AT_ONCE).map((entry) => call(entry.service, entry.environment)),
      )
      failed += results.filter((result) => result.status === 'rejected').length
    }
    setPicked(new Set())
    setBusy(false)
    if (failed > 0) toast.error(t('registry.bulk.failed', { failed, count: rows.length }))
    else {
      const back = retired ? restoreService : retireService
      toast.ok(tn(retired ? 'registry.bulk.retired' : 'registry.bulk.restored', rows.length), {
        label: t('common.undo'),
        run: () => void Promise.allSettled(rows.map((entry) => back(entry.service, entry.environment))).then(load),
      })
    }
    await load()
  }

  async function purge(entry: RegistryEntry) {
    try {
      const result = await purgeService(entry.service, {
        environment: entry.environment,
        confirm: entry.service,
      })
      setPurging(null)
      // The count, not a bare "done": the deletes are background mutations and
      // the operator is owed the difference between what was asked and what has
      // already happened.
      toast.ok(
        t('registry.purged', {
          service: entry.service,
          tables: String(result.purged?.length ?? 0),
        }),
      )
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.purge'))
    }
  }

  const toRetire = selected.filter((entry) => !entry.retired_at)
  const toRestore = selected.filter((entry) => entry.retired_at)

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('registry.note')}</p>

      <div className="registry-toolbar">
        <NameSearch label={t('registry.search')} />
        <div className="segmented" role="group" aria-label={t('registry.lifecycle')}>
          {LIFECYCLES.map((choice) => (
            <button
              key={choice}
              type="button"
              className="button"
              aria-pressed={lifecycle === choice}
              onClick={() => setView('lifecycle', choice === 'active' ? '' : choice)}
            >
              {t(`registry.lifecycle.${choice}`)} <span className="num">{counts[choice]}</span>
            </button>
          ))}
        </div>
        <label className="admin-check">
          <input
            type="checkbox"
            checked={unfiled}
            onChange={(event) => setView('unfiled', event.target.checked ? '1' : '')}
          />
          {t('registry.unfiled')}
        </label>
        <Select
          label={t('registry.order')}
          value={order}
          onChange={(value) => setView('order', value === 'recent' ? '' : value)}
          options={ORDERS.map((choice) => ({ value: choice, label: t(`registry.order.${choice}`) }))}
        />
        <Link className="button registry-connect" to="/setup">
          {t('registry.connect')}
        </Link>
      </div>

      {mayEdit && selected.length > 0 && (
        <div className="registry-bulk" role="group" aria-label={t('registry.bulk')}>
          <span>{tn('registry.selected', selected.length)}</span>
          {toRetire.length > 0 && (
            <button type="button" className="button" disabled={busy} onClick={() => void setRetiredMany(toRetire, true)}>
              {t('registry.bulk.retire')}
            </button>
          )}
          {toRestore.length > 0 && (
            <button type="button" className="button" disabled={busy} onClick={() => void setRetiredMany(toRestore, false)}>
              {t('registry.bulk.restore')}
            </button>
          )}
          <button type="button" className="button" disabled={busy} onClick={() => setPicked(new Set())}>
            {t('registry.bulk.clear')}
          </button>
        </div>
      )}

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('registry.empty')} <Link to="/setup">{t('registry.emptyAction')}</Link>
        </ListEmpty>
      ) : filtered.length === 0 ? (
        <p className="admin-empty">{query || unfiled ? t('list.filter.none') : t(`registry.none.${lifecycle}`)}</p>
      ) : (
        <>
          <div className="table-scroll">
            <table className="admin-table registry-table">
              <thead>
                <tr>
                  {mayEdit && (
                    <th scope="col" className="registry-pick">
                      <input
                        type="checkbox"
                        aria-label={t('registry.selectAll', { count: filtered.length })}
                        checked={allSelected}
                        ref={(box) => {
                          if (box) box.indeterminate = selected.length > 0 && !allSelected
                        }}
                        onChange={() =>
                          setPicked(allSelected ? new Set() : new Set(filtered.map((entry) => entry.id)))
                        }
                      />
                    </th>
                  )}
                  <th scope="col">{t('admin.column.service')}</th>
                  <th scope="col">{t('admin.column.environment')}</th>
                  <th scope="col">{t('admin.column.application')}</th>
                  <th scope="col">{t('admin.column.owner')}</th>
                  <th scope="col">{t('admin.column.tier')}</th>
                  <th scope="col">{t('admin.column.repository')}</th>
                  <th scope="col">{t('admin.column.runbook')}</th>
                  <th scope="col">{t('admin.column.lastSeen')}</th>
                  <th scope="col" className="registry-actions">{t('admin.actions')}</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((entry) => (
                  <tr key={entry.id} className={entry.retired_at ? 'admin-row-off' : undefined}>
                    {mayEdit && (
                      <td className="registry-pick">
                        <input
                          type="checkbox"
                          aria-label={t('registry.select', { service: entry.service })}
                          checked={picked.has(entry.id)}
                          onChange={() => toggle(entry)}
                        />
                      </td>
                    )}
                    <td className="registry-service">
                      {entry.display_name || entry.service}
                      {entry.retired_at && (
                        <span className="admin-chip">{t('registry.retiredChip')}</span>
                      )}
                      {stillSending(entry) && (
                        <span className="admin-chip admin-chip-warn">
                          {t('registry.stillSending')}
                        </span>
                      )}
                    </td>
                    <td>{entry.environment}</td>
                    <td>
                      {/* The discovered namespace is the placeholder: an empty
                          field is not "no application" but "what telemetry says",
                          and the reader should see what that is. */}
                      <input
                        type="text"
                        aria-label={t('registry.applicationOf', { service: entry.service })}
                        placeholder={entry.namespace || t('registry.application.none')}
                        title={entry.namespace ? t('registry.application.discovered', { namespace: entry.namespace }) : undefined}
                        defaultValue={entry.application ?? ''}
                        maxLength={64}
                        disabled={!mayEdit}
                        onBlur={(event) => {
                          const value = event.target.value.trim()
                          if (value !== (entry.application ?? '')) void save(entry, { application: value })
                        }}
                      />
                    </td>
                    {/* Only a changed field is a write: tabbing across a row is
                        how somebody reaches the next one, and every field it
                        crossed would otherwise land in the audit log as an edit. */}
                    <td>
                      <input
                        type="text"
                        aria-label={t('registry.ownerOf', { service: entry.service })}
                        defaultValue={entry.team}
                        disabled={!mayEdit}
                        onBlur={(event) => {
                          if (event.target.value !== entry.team) void save(entry, { team: event.target.value })
                        }}
                      />
                    </td>
                    <td>
                      <Select
                        label={t('registry.tierOf', { service: entry.service })}
                        value={String(entry.tier)}
                        disabled={!mayEdit}
                        onChange={(value) => void save(entry, { tier: Number(value) })}
                        options={TIERS.map((tier) => ({ value: String(tier), label: String(tier) }))}
                      />
                    </td>
                    <td>
                      <input
                        type="url"
                        aria-label={t('registry.repositoryOf', { service: entry.service })}
                        defaultValue={entry.repository_url}
                        disabled={!mayEdit}
                        onBlur={(event) => {
                          if (event.target.value !== entry.repository_url) void save(entry, { repository_url: event.target.value })
                        }}
                      />
                    </td>
                    <td>
                      <input
                        type="url"
                        aria-label={t('registry.runbookOf', { service: entry.service })}
                        defaultValue={entry.runbook_url}
                        disabled={!mayEdit}
                        onBlur={(event) => {
                          if (event.target.value !== entry.runbook_url) void save(entry, { runbook_url: event.target.value })
                        }}
                      />
                    </td>
                    <td className="registry-seen" title={formatClock(entry.last_seen_at)}>
                      {formatRelative(entry.last_seen_at)}
                    </td>
                    <td className="registry-actions">
                      <div className="admin-actions">
                        {mayEdit && (
                          <button
                            type="button"
                            className="button"
                            onClick={() => void setRetired(entry, !entry.retired_at)}
                          >
                            {t(entry.retired_at ? 'registry.restore' : 'registry.retire')}
                          </button>
                        )}
                        {/* Purge appears only where it can actually be used. A
                            button that is always there and always answers 409
                            teaches an operator that the console is lying to them
                            about what is possible. */}
                        {mayPurge && entry.retired_at && (
                          <button
                            type="button"
                            className="button button-danger"
                            onClick={() => setPurging(entry)}
                          >
                            {t('registry.purge')}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Pager page={page} label={t('registry.pages')} />
        </>
      )}

      {purging && (
        <PurgeDialog
          entry={purging}
          onCancel={() => setPurging(null)}
          onConfirm={() => void purge(purging)}
        />
      )}
    </div>
  )
}

/*
 * The purge confirmation.
 *
 * The typed name is not decoration: the API refuses a purge whose `confirm`
 * does not repeat the service name, so this dialog is the console's half of a
 * rule that holds without it. It exists because a purge is reached from a table
 * of rows that all look alike, and the row under the pointer is not always the
 * row in the operator's head.
 */
function PurgeDialog({
  entry,
  onCancel,
  onConfirm,
}: {
  entry: RegistryEntry
  onCancel: () => void
  onConfirm: () => void
}) {
  const t = useT()
  const [typed, setTyped] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)
  const dialogRef = useDialog<HTMLDivElement>({
    open: true,
    onClose: onCancel,
    initialFocus: inputRef,
  })

  const matches = typed === entry.service

  return (
    <div className="admin-backdrop">
      <div
        ref={dialogRef}
        className="admin-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="purge-title"
      >
        <h2 id="purge-title" className="admin-subhead">
          {t('registry.purgeTitle', { service: entry.service })}
        </h2>
        <p className="admin-note">{t('registry.purgeBody')}</p>
        <p className="admin-note">{t('registry.purgePending')}</p>

        <label className="admin-fields-title" htmlFor="purge-confirm">
          {t('registry.purgeConfirm', { service: entry.service })}
        </label>
        <input
          id="purge-confirm"
          ref={inputRef}
          type="text"
          value={typed}
          autoComplete="off"
          onChange={(event) => setTyped(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && matches) onConfirm()
          }}
        />

        <div className="admin-actions">
          <button type="button" className="button" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button
            type="button"
            className="button button-danger"
            disabled={!matches}
            onClick={onConfirm}
          >
            {t('registry.purge')}
          </button>
        </div>
      </div>
    </div>
  )
}
