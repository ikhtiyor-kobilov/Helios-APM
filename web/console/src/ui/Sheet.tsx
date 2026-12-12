import { useId } from 'react'
import type { ReactNode } from 'react'
import { createPortal } from 'react-dom'

import { useT } from '../i18n/I18nProvider'
import { useDialog } from './useDialog'
import './Sheet.css'

/*
 * A form that slides in from the side, over the list it adds to.
 *
 * The admin screens put their "add" forms above the table, always open: four
 * inputs nobody was using took the top of every page, and the table — what
 * the page is for — started below the fold. A sheet keeps the form one click
 * away and the list on screen behind it, so the new row is seen arriving.
 *
 * Modal by useDialog's rules (focus in, Tab kept, Escape out); portalled to
 * the body because .shell-main is its own stacking context.
 */

export function Sheet({
  title,
  description,
  onClose,
  children,
}: {
  title: string
  description?: string
  onClose: () => void
  children: ReactNode
}) {
  const t = useT()
  const titleId = useId()
  const ref = useDialog<HTMLDivElement>({ open: true, onClose })
  return createPortal(
    <div className="sheet-scrim" onPointerDown={(event) => event.target === event.currentTarget && onClose()}>
      <div className="sheet" role="dialog" aria-modal="true" aria-labelledby={titleId} ref={ref}>
        <header className="sheet-head">
          <div>
            <h2 id={titleId} className="sheet-title">
              {title}
            </h2>
            {description && <p className="sheet-description">{description}</p>}
          </div>
          <button type="button" className="button" onClick={onClose}>
            {t('common.close')}
          </button>
        </header>
        <div className="sheet-body">{children}</div>
      </div>
    </div>,
    document.body,
  )
}
