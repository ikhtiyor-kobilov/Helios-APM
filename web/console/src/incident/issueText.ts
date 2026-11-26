import type { Params } from '../i18n/i18n'
import type { Issue } from '../lib/api'

type Translate = (key: string, params?: Params) => string

/** What an issue with no exception and no message recorded: its HTTP status
 *  class (the API groups by class, so 500 means 5xx) and where it went. */
export function issueWithoutException(t: Translate, issue: Issue): string {
  const where = issue.dependency || issue.endpoint || ''
  const text = issue.http_status
    ? t('issue.noException.status', { status: `${Math.floor(issue.http_status / 100)}xx` })
    : t('issue.noException.none')
  return where ? `${text} · ${where}` : text
}
