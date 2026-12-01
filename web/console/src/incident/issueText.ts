import type { Params } from '../i18n/i18n'
import type { Issue } from '../lib/api'

type Translate = (key: string, params?: Params) => string

/** What an issue with no exception and no message says instead: the line its
 *  request wrote to its log, else its HTTP status class (the API groups by
 *  class, so 500 means 5xx), then where it went. */
export function issueWithoutMessage(t: Translate, issue: Issue): string {
  const where = issue.dependency || issue.endpoint || ''
  const text = issue.log_message
    ? t('issue.log', { message: issue.log_message })
    : issue.http_status
      ? `HTTP ${Math.floor(issue.http_status / 100)}xx`
      : t('advice.no_detail.title')
  return where ? `${text} · ${where}` : text
}

/** What an issue recorded, as recorded: its exception and its real message
 *  (never the shape with `?` for every number), else what it says instead. */
export function issueRecorded(t: Translate, issue: Issue): string {
  const message = issue.sample_message || issue.message || ''
  if (issue.exception && message) return `${issue.exception}: ${message}`
  return issue.exception || message || issueWithoutMessage(t, issue)
}
