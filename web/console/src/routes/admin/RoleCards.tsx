import { useT } from '../../i18n/I18nProvider'
import type { Role } from '../../lib/api'
import { ChoiceCards } from '../../ui/ChoiceCards'

/*
 * The four roles, each with what it adds, for the forms that hand one out.
 *
 * "Editor" in a dropdown says nothing about whether the person can delete a
 * channel; the card says what the role may do on top of the one before it
 * (internal/auth/rbac.go builds them the same way, each extending the last),
 * so the choice is made knowing what it gives away.
 */

export const ROLES: Role[] = ['viewer', 'editor', 'admin', 'owner']

export function RoleCards({ value, onChange, legend }: { value: Role; onChange: (role: Role) => void; legend?: string }) {
  const t = useT()
  return (
    <ChoiceCards
      legend={legend ?? t('users.field.role')}
      value={value}
      onChange={(next) => onChange(next as Role)}
      choices={ROLES.map((role) => ({ value: role, label: t(`role.${role}`), hint: t(`role.${role}.hint`) }))}
    />
  )
}
