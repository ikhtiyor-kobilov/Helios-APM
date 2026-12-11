import { useResource } from '../../hooks/useResource'
import { useT } from '../../i18n/I18nProvider'
import { getAccessModel } from '../../lib/api'
import { ErrorState, Spinner } from '../../ui/primitives'
import './admin.css'

/*
 * What each role may do, drawn from what the server enforces: a copy of the matrix
 * kept in the console would be a copy that drifts.
 */

export function AccessMatrix() {
  const t = useT()
  const loaded = useResource((signal) => getAccessModel(signal), [], 0)

  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />
  const model = loaded.data
  if (!model) return <Spinner />

  return (
    <section className="admin-panel">
      <h2 className="account-page-heading">{t('access.title')}</h2>
      <p className="admin-note">{t('access.note')}</p>
      <div className="table-scroll">
        <table className="admin-table access-matrix">
          <caption className="visually-hidden">{t('access.title')}</caption>
          <thead>
            <tr>
              <th scope="col">{t('access.permission')}</th>
              {model.roles.map(({ role }) => (
                <th scope="col" key={role} className="align-center">
                  {t(`role.${role}`)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {model.permissions.map((permission) => (
              <tr key={permission}>
                <th scope="row">
                  <code>{permission}</code>
                </th>
                {model.roles.map(({ role, permissions }) => {
                  const has = permissions.includes(permission)
                  return (
                    <td key={role} className="align-center">
                      {/* aria-label on a bare span is dropped by most screen readers, so the answer is text. */}
                      <span className={has ? 'access-yes' : 'access-no'} aria-hidden="true">
                        {has ? '✓' : '—'}
                      </span>
                      <span className="visually-hidden">{has ? t('access.yes') : t('access.no')}</span>
                    </td>
                  )
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}
