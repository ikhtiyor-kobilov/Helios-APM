import { useEffect, useState } from 'react'

import { copyText } from '../lib/clipboard'
import { useT } from '../i18n/I18nProvider'

/*
 * The console's one copy button. Every copy used to be an inline
 * `navigator.clipboard?.writeText(...)` with no answer either way, so a copy
 * that failed (plain HTTP, which is how HELIOS is usually opened) looked the
 * same as one that worked. This one says which, then goes back to its label.
 */

type State = 'idle' | 'copied' | 'failed'

/** Long enough to be read, short enough that a second copy is not confused
 *  with the first. */
const ANSWER_MS = 1800

export function CopyButton({ text, label, className }: { text: string; label?: string; className?: string }) {
  const t = useT()
  const [state, setState] = useState<State>('idle')

  useEffect(() => {
    if (state === 'idle') return
    const timer = window.setTimeout(() => setState('idle'), ANSWER_MS)
    return () => window.clearTimeout(timer)
  }, [state])

  const shown = state === 'copied' ? t('copy.done') : state === 'failed' ? t('copy.failed') : (label ?? t('copy.label'))

  return (
    <button
      type="button"
      className={['button', 'copy-button', className].filter(Boolean).join(' ')}
      data-state={state}
      onClick={async () => setState((await copyText(text)) ? 'copied' : 'failed')}
    >
      {shown}
    </button>
  )
}
