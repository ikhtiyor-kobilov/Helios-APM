import { useI18n } from '../i18n/I18nProvider'

/** How many tiers an application has, and how many of them took requests in
 *  the window: the Tiers tab lists only those, and "4 tiers" above a tab of
 *  two read as a contradiction. The quiet ones are named on hover. Without
 *  `active` (the read that says who took requests failed) only the count. */
export function TierCount({
  members,
  active,
  className,
}: {
  members: readonly string[]
  active: ReadonlySet<string> | undefined
  className?: string
}) {
  const { t, tn } = useI18n()
  const quiet = active ? members.filter((member) => !active.has(member)) : []
  if (quiet.length === 0) return <span className={className}>{tn('apps.tierCount', members.length)}</span>
  return (
    <span className={className} title={t('apps.tierCount.quiet.hint', { names: quiet.join(', ') })}>
      {t('apps.tierCount.quiet', { count: members.length, active: members.length - quiet.length })}
    </span>
  )
}
