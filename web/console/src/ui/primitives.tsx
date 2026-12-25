import { useId } from 'react'
import type { CSSProperties, ReactNode } from 'react'

import { ApiError } from '../lib/api/client'
import { HEALTH_KEY, HEALTH_VAR } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import { Sparkline } from '../charts/Sparkline'
import type { Health } from '../lib/health'
import './primitives.css'

/* --- panel ---------------------------------------------------------------- */

/*
 * What a panel shows, said once, behind a mark beside its title.
 *
 * Every panel used to carry its explanation as a line of text under the title,
 * and on a page of eight panels that was a fifth of the screen spent telling a
 * reader who already knows what "Errors" means what "Errors" means. The text
 * is still there for the one who does not — on hover and on focus, and always
 * to a screen reader, which is handed it as the button's description.
 */
function InfoTip({ children }: { children: ReactNode }) {
  const t = useT()
  const id = useId()
  return (
    <span className="info-tip">
      <button type="button" className="info-tip-mark" aria-label={t('common.learnMore')} aria-describedby={id}>
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <circle cx="8" cy="8" r="6.5" />
          <path d="M8 7.2v4M8 4.9v.1" />
        </svg>
      </button>
      <span className="info-tip-body" role="tooltip" id={id}>
        {children}
      </span>
    </span>
  )
}

export function Panel({
  title,
  subtitle,
  actions,
  flush,
  children,
  className = '',
}: {
  title?: ReactNode
  subtitle?: ReactNode
  actions?: ReactNode
  /** Removes the body padding, for a panel whose child is a table or canvas. */
  flush?: boolean
  children: ReactNode
  className?: string
}) {
  return (
    <section className={`panel ${className}`}>
      {(title || actions) && (
        <header className="panel-head">
          <div className="panel-titles">
            {title && <h2 className="panel-title">{title}</h2>}
            {subtitle && title ? <InfoTip>{subtitle}</InfoTip> : subtitle && <p className="panel-subtitle">{subtitle}</p>}
          </div>
          {actions && <div className="panel-actions">{actions}</div>}
        </header>
      )}
      <div className={flush ? 'panel-body panel-body-flush' : 'panel-body'}>{children}</div>
    </section>
  )
}

/* --- health --------------------------------------------------------------- */

export function StatusDot({ health, title, decorative = false }: { health: Health; title?: string; decorative?: boolean }) {
  const t = useT()
  const label = t(HEALTH_KEY[health])
  // decorative: the state is already printed beside the dot, so it would be heard twice.
  const name = decorative ? { 'aria-hidden': true } : { title: title ?? label, role: 'img', 'aria-label': label }
  return <span className={`status-dot status-${health}`} style={{ '--dot': HEALTH_VAR[health] } as CSSProperties} {...name} />
}

export function HealthBadge({ health }: { health: Health }) {
  const t = useT()
  return (
    <span
      className={`badge badge-${health}`}
      style={{ '--tone': HEALTH_VAR[health] } as CSSProperties}
    >
      <StatusDot health={health} decorative />
      {t(HEALTH_KEY[health])}
    </span>
  )
}

/* --- small pieces --------------------------------------------------------- */

export function Pill({ children, title }: { children: ReactNode; title?: string }) {
  return (
    <span className="pill" title={title}>
      {children}
    </span>
  )
}

/*
 * A vital sign: what it is, how much, which way it moved, and its shape.
 *
 * A number alone answers "how much" and leaves "is that bad" to the reader's
 * memory of last week. The change since the window before (`delta`, usually a
 * <Delta>) answers which way, and the trend line answers whether it is a step
 * or a spike — the three things a reader looks for, in the order they look.
 */
export function Stat({
  label,
  value,
  hint,
  tone,
  delta,
  trend,
}: {
  label: string
  value: ReactNode
  hint?: ReactNode
  tone?: Health
  delta?: ReactNode
  /** The metric over the window, oldest first. Drawn when it has two points. */
  trend?: number[]
}) {
  const color = tone ? HEALTH_VAR[tone] : 'var(--secondary-500)'
  return (
    <div className="stat" style={tone ? ({ '--tone': HEALTH_VAR[tone] } as CSSProperties) : undefined}>
      <div className="stat-top">
        <div className="stat-label">{label}</div>
        {delta && <div className="stat-delta">{delta}</div>}
      </div>
      <div className={tone ? 'stat-value num stat-toned' : 'stat-value num'}>{value}</div>
      {hint && (
        <div className="stat-hint" title={typeof hint === 'string' ? hint : undefined}>
          {hint}
        </div>
      )}
      {trend && trend.length > 1 && (
        <div className="stat-trend">
          <Sparkline values={trend} label={label} color={color} width={240} height={30} />
        </div>
      )}
    </div>
  )
}

export function Spinner({ label }: { label?: string }) {
  const t = useT()
  const text = label ?? t('common.loading')
  return (
    <div className="spinner" role="status" aria-live="polite">
      <span className="spinner-head">
        <span className="spinner-ring" aria-hidden="true" />
        <span className="spinner-label">{text}</span>
      </span>
      {/* Grey lines where the content will be: the block keeps roughly the
          height it is about to have, so the page does not jump when the data
          lands, and the eye already knows it is waiting for rows. */}
      <span className="skeleton" aria-hidden="true">
        <i />
        <i />
        <i />
      </span>
    </div>
  )
}

export function EmptyState({ title, hint, action }: { title: string; hint?: ReactNode; action?: ReactNode }) {
  return (
    <div className="state-block">
      <p className="state-title">{title}</p>
      {hint && <p className="state-hint">{hint}</p>}
      {action}
    </div>
  )
}

export function ErrorState({ error, onRetry }: { error: Error; onRetry?: () => void }) {
  const t = useT()
  return (
    <div className="state-block state-error" role="alert">
      <p className="state-title">{t('state.error.title')}</p>
      {/* The server's own words, left as it wrote them; the two the client
          writes itself — no answer, no connection — in the reader's language. */}
      <p className="state-hint">
        {error instanceof ApiError && error.code === 'timeout'
          ? t('state.error.timeout')
          : error instanceof ApiError && error.code === 'network'
            ? t('state.error.network')
            : error.message}
      </p>
      {error instanceof ApiError && error.requestId && (
        <p className="state-hint state-ref">{t('state.error.ref', { id: error.requestId })}</p>
      )}
      {onRetry && (
        <button type="button" className="button" onClick={onRetry}>
          {t('common.retry')}
        </button>
      )}
    </div>
  )
}

/** A page header: a title, an optional count, and controls on the right. */
export function PageHeader({
  title,
  meta,
  actions,
}: {
  title: ReactNode
  meta?: ReactNode
  actions?: ReactNode
}) {
  return (
    <header className="page-head">
      <div>
        <h1 className="page-title">{title}</h1>
        {meta && <div className="page-meta">{meta}</div>}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </header>
  )
}
