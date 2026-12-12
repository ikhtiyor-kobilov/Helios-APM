import { copyText } from '../lib/clipboard'
import { formatSpan, resolveRange } from '../lib/timeRange'
import { momentLink } from '../lib/momentLink'
import { useT } from '../i18n/I18nProvider'
import { useQueryState } from '../state/query'
import { useToast } from '../ui/Toast'

/*
 * "Share this moment": the address of this page with its window pinned (see
 * lib/momentLink), on the clipboard. The toast says which minutes it holds, so
 * the person pasting it knows what the other side will see.
 */
export function ShareMoment() {
  const t = useT()
  const toast = useToast()
  const { range } = useQueryState()

  const share = async () => {
    const now = new Date()
    const link = momentLink(window.location.href, range, now)
    const { from, to } = resolveRange(range, now)
    if (await copyText(link)) toast.ok(t('share.copied', { span: formatSpan(from, to) }))
    else toast.error(t('share.failed'))
  }

  return (
    <button type="button" className="appbar-icon" onClick={share} aria-label={t('share.label')} title={t('share.hint')}>
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M6.6 9.4a3 3 0 0 0 4.2 0l2.1-2.1a3 3 0 0 0-4.2-4.2l-.9.9" />
        <path d="M9.4 6.6a3 3 0 0 0-4.2 0L3.1 8.7a3 3 0 0 0 4.2 4.2l.9-.9" />
      </svg>
    </button>
  )
}
