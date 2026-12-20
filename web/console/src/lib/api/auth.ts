import { apiPut, apiDelete, apiGet, apiPatch, apiPost } from './client'
import type { AccessModel, AdminUser, Principal, Role, SessionSummary, UserAccess, UserPreferences } from './types'

/* --- identity endpoints --------------------------------------------------- */

export function getPrincipal(signal?: AbortSignal): Promise<Principal> {
  return apiGet<Principal>('/auth/me', signal ? { signal } : {})
}

export function login(email: string, password: string, code?: string): Promise<Principal> {
  return apiPost<Principal>('/auth/login', code ? { email, password, code } : { email, password })
}

/* --- two-step sign-in ----------------------------------------------------- */

export interface TOTPStatus {
  enabled: boolean
  recovery_left: number
}

export function getTOTP(signal?: AbortSignal): Promise<TOTPStatus> {
  return apiGet<TOTPStatus>('/auth/totp', signal ? { signal } : {})
}

/** A new pending secret; nothing changes for sign-in until enableTOTP. */
export function setupTOTP(): Promise<{ secret: string; uri: string }> {
  return apiPost<{ secret: string; uri: string }>('/auth/totp/setup', {})
}

/** Confirms the pending secret; the recovery codes exist in this answer only. */
export function enableTOTP(code: string): Promise<{ recovery_codes: string[] }> {
  return apiPost<{ recovery_codes: string[] }>('/auth/totp/enable', { code })
}

export function disableTOTP(password: string): Promise<void> {
  return apiPost<void>('/auth/totp/disable', { password })
}

/** An administrator turning off somebody's two-step sign-in after they lost
 *  the phone and the recovery codes. */
export function resetUserTOTP(id: number): Promise<void> {
  return apiDelete<void>(`/admin/users/${id}/totp`)
}

export function logout(): Promise<void> {
  return apiPost<void>('/auth/logout', {})
}

/** Changes the signed-in user's password. The server ends every other session
 *  of theirs on success; this one stays. */
export function changePassword(input: { current_password: string; new_password: string }): Promise<void> {
  return apiPost<void>('/auth/password', input)
}

export function getSessions(signal?: AbortSignal): Promise<{ sessions: SessionSummary[] | null }> {
  return apiGet<{ sessions: SessionSummary[] | null }>('/auth/sessions', signal ? { signal } : {})
}

export function revokeSession(id: number): Promise<void> {
  return apiDelete<void>(`/auth/sessions/${id}`)
}

/** Ends every session of the caller's but this one, in one request. */
export function revokeOtherSessions(): Promise<void> {
  return apiDelete<void>('/auth/sessions')
}

/** The newest "What's new" entry the signed-in person has seen; null when they
 *  have never opened the console. */
export function getWhatsNewSeen(signal?: AbortSignal): Promise<{ seen: number | null }> {
  return apiGet<{ seen: number | null }>('/auth/whats-new', signal ? { signal } : {})
}

export function markWhatsNewSeen(seen: number): Promise<void> {
  return apiPost<void>('/auth/whats-new', { seen })
}

/** Who could change who gets in yet has no second factor, and how many valid
 *  sessions have gone unused for a week (GET /admin/security). */
export interface AdminSecurity {
  without_2fa: { id: number; email: string; role: Role }[]
  sessions: { active: number; idle: number }
}

export function getAdminSecurity(signal?: AbortSignal): Promise<AdminSecurity> {
  return apiGet<AdminSecurity>('/admin/security', signal ? { signal } : {})
}

/** Ends every session unused for a week, on every account but the caller's own. */
export function signOutIdleSessions(): Promise<{ signed_out: number }> {
  return apiPost<{ signed_out: number }>('/admin/security/sign-out-idle', {})
}

export function getUsers(signal?: AbortSignal): Promise<{ users: AdminUser[] }> {
  return apiGet<{ users: AdminUser[] }>('/admin/users', signal ? { signal } : {})
}

export function createUser(input: {
  email: string
  display_name: string
  role: Role
  password: string
}): Promise<AdminUser> {
  return apiPost<AdminUser>('/admin/users', input)
}

export function updateUser(
  id: number,
  patch: { display_name?: string; role?: Role; is_active?: boolean; password?: string },
): Promise<AdminUser> {
  return apiPatch<AdminUser>(`/admin/users/${id}`, patch)
}

export function getAccessModel(signal?: AbortSignal): Promise<AccessModel> {
  return apiGet<AccessModel>('/admin/access-model', signal ? { signal } : {})
}

export function getUserAccess(id: number, signal?: AbortSignal): Promise<UserAccess> {
  return apiGet<UserAccess>(`/admin/users/${id}/access`, signal ? { signal } : {})
}

export function setUserAccess(
  id: number,
  access: { scope_mode: 'all' | 'teams'; applications: string[]; denied_sections: string[] },
): Promise<UserAccess> {
  return apiPut<UserAccess>(`/admin/users/${id}/access`, access)
}

export function signOutUser(id: number): Promise<void> {
  return apiPost<void>(`/admin/users/${id}/sign-out`, {})
}

export function getPreferences(signal?: AbortSignal): Promise<UserPreferences> {
  return apiGet<UserPreferences>('/auth/preferences', signal ? { signal } : {})
}

export function setPreferences(preferences: UserPreferences): Promise<UserPreferences> {
  return apiPut<UserPreferences>('/auth/preferences', preferences)
}

export function deleteUser(id: number): Promise<void> {
  return apiDelete<void>(`/admin/users/${id}`)
}
