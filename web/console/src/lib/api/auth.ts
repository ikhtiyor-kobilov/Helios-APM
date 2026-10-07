import { apiDelete, apiGet, apiPatch, apiPost } from './client'
import type { AdminUser, Principal, Role } from './types'

/* --- identity endpoints --------------------------------------------------- */

export function getPrincipal(signal?: AbortSignal): Promise<Principal> {
  return apiGet<Principal>('/auth/me', signal ? { signal } : {})
}

export function login(email: string, password: string): Promise<Principal> {
  return apiPost<Principal>('/auth/login', { email, password })
}

export function logout(): Promise<void> {
  return apiPost<void>('/auth/logout', {})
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
  patch: { display_name?: string; role?: Role; is_active?: boolean },
): Promise<AdminUser> {
  return apiPatch<AdminUser>(`/admin/users/${id}`, patch)
}

export function deleteUser(id: number): Promise<void> {
  return apiDelete<void>(`/admin/users/${id}`)
}
