import type { CSSProperties, ReactNode } from 'react'

import { ApiError } from '../lib/api/client'
import { HEALTH_KEY, HEALTH_VAR } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import type { Health } from '../lib/health'
import './primitives.css'

/* --- panel ---------------------------------------------------------------- */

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
            {subtitle && <p className="panel-subtitle">{subtitle}</p>}
          </div>
          {actions && <div className="panel-actions">{actions}</div>}
        </header>
      )}
      <div className={flush ? 'panel-body panel-body-flush' : 'panel-body'}>{children}</div>
    </section>
  )
}

/* --- health --------------------------------------------------------------- */

export function StatusDot({ health, title }: { health: Health; title?: string }) {
  const t = useT()
  const label = t(HEALTH_KEY[health])
  return (
    <span
      className={`status-dot status-${health}`}
      style={{ '--dot': HEALTH_VAR[health] } as CSSProperties}
      title={title ?? label}
      role="img"
      aria-label={label}
    />
  )
}

export function HealthBadge({ health }: { health: Health }) {
  const t = useT()
  return (
    <span
      className={`badge badge-${health}`}
      style={{ '--tone': HEALTH_VAR[health] } as CSSProperties}
    >
      <StatusDot health={health} />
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

export function Stat({
  label,
  value,
  hint,
  tone,
}: {
  label: string
  value: ReactNode
  hint?: ReactNode
  tone?: Health
}) {
  return (
    <div className="stat" style={tone ? ({ '--tone': HEALTH_VAR[tone] } as CSSProperties) : undefined}>
      <div className="stat-label">{label}</div>
      <div className={tone ? 'stat-value num stat-toned' : 'stat-value num'}>{value}</div>
      {hint && <div className="stat-hint">{hint}</div>}
    </div>
  )
}

export function Spinner({ label }: { label?: string }) {
  const t = useT()
  const text = label ?? t('common.loading')
  return (
    <div className="spinner" role="status" aria-live="polite">
      <span className="spinner-ring" aria-hidden="true" />
      <span className="spinner-label">{text}</span>
    </div>
  )
}

export function EmptyState({ title, hint }: { title: string; hint?: ReactNode }) {
  return (
    <div className="state-block">
      <p className="state-title">{title}</p>
      {hint && <p className="state-hint">{hint}</p>}
    </div>
  )
}

export function ErrorState({ error, onRetry }: { error: Error; onRetry?: () => void }) {
  const t = useT()
  return (
    <div className="state-block state-error" role="alert">
      <p className="state-title">{t('state.error.title')}</p>
      {/* The server's own words, left as it wrote them. */}
      <p className="state-hint">{error.message}</p>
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
