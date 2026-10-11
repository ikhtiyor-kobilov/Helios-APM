import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'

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
import { Select } from '../../ui/Select'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'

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
 */

const TIERS = [0, 1, 2, 3, 4, 5]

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
  const t = useT()
  const { can } = useAuth()
  const mayEdit = can('services:write')
  const mayPurge = can('services:purge')

  const [entries, setEntries] = useState<RegistryEntry[]>([])
  const [showRetired, setShowRetired] = useState(false)
  const toast = useToast()
  /* `error` is the table's own: a registry that could not be read has nothing
     to show, so it says so where the rows would have been. What an action did
     — retired, restored, purged, or refused — is a message about a row in a
     table twenty rows long, and goes to the corner instead. */
  const [error, setError] = useState<string | null>(null)
  const [purging, setPurging] = useState<RegistryEntry | null>(null)

  const load = useCallback(
    async (includeRetired: boolean) => {
      try {
        const response = await getRegistry({ includeRetired })
        setEntries(response.services ?? [])
        setError(null)
      } catch (failure) {
        setError(failure instanceof ApiError ? failure.message : t('admin.error.registry'))
      }
    },
    [t],
  )

  useEffect(() => {
    void load(showRetired)
  }, [load, showRetired])

  async function save(entry: RegistryEntry, patch: Partial<RegistryEntry>) {
    setEntries((current) =>
      current.map((row) => (row.id === entry.id ? { ...row, ...patch } : row)),
    )
    try {
      await updateRegistryEntry(entry.service, { environment: entry.environment, ...patch })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.save'))
      await load(showRetired)
    }
  }

  async function setRetired(entry: RegistryEntry, retired: boolean) {
    try {
      const call = retired ? retireService : restoreService
      await call(entry.service, entry.environment)
      toast.ok(t(retired ? 'registry.retired' : 'registry.restored', { service: entry.service }))
      await load(showRetired)
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.save'))
    }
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
      await load(showRetired)
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.purge'))
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('registry.note')}</p>

      <div className="admin-form">
        <Link className="button" to="/setup">
          {t('registry.connect')}
        </Link>
        <button
          type="button"
          className="button"
          aria-pressed={showRetired}
          onClick={() => setShowRetired((on) => !on)}
        >
          {t('registry.showRetired')}
        </button>
      </div>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <p className="admin-empty">
          {t('registry.empty')} <Link to="/setup">{t('registry.emptyAction')}</Link>
        </p>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.service')}</th>
                <th scope="col">{t('admin.column.environment')}</th>
                <th scope="col">{t('admin.column.application')}</th>
                <th scope="col">{t('admin.column.owner')}</th>
                <th scope="col">{t('admin.column.tier')}</th>
                <th scope="col">{t('admin.column.repository')}</th>
                <th scope="col">{t('admin.column.runbook')}</th>
                <th scope="col">{t('admin.column.lastSeen')}</th>
                <th scope="col">{t('admin.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((entry) => (
                <tr key={entry.id} className={entry.retired_at ? 'admin-row-off' : undefined}>
                  <td>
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
                      onBlur={(event) => {
                        const value = event.target.value.trim()
                        if (value !== (entry.application ?? '')) void save(entry, { application: value })
                      }}
                    />
                  </td>
                  <td>
                    <input
                      type="text"
                      aria-label={t('registry.ownerOf', { service: entry.service })}
                      defaultValue={entry.team}
                      onBlur={(event) => void save(entry, { team: event.target.value })}
                    />
                  </td>
                  <td>
                    <Select
                      label={t('registry.tierOf', { service: entry.service })}
                      value={String(entry.tier)}
                      onChange={(value) => void save(entry, { tier: Number(value) })}
                      options={TIERS.map((tier) => ({ value: String(tier), label: String(tier) }))}
                    />
                  </td>
                  <td>
                    <input
                      type="url"
                      aria-label={t('registry.repositoryOf', { service: entry.service })}
                      defaultValue={entry.repository_url}
                      onBlur={(event) => void save(entry, { repository_url: event.target.value })}
                    />
                  </td>
                  <td>
                    <input
                      type="url"
                      aria-label={t('registry.runbookOf', { service: entry.service })}
                      defaultValue={entry.runbook_url}
                      onBlur={(event) => void save(entry, { runbook_url: event.target.value })}
                    />
                  </td>
                  <td>{entry.last_seen_at.slice(0, 16).replace('T', ' ')}</td>
                  <td>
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
