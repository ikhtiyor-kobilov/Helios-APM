import { afterEach, describe, expect, it } from 'vitest'

import type { AuditEntry } from '../../lib/api'
import { setClock } from '../../lib/clock'
import { actionKind, actionPath, auditCSV, groupByDay } from './auditView'

afterEach(() => setClock({}))

const entry = (patch: Partial<AuditEntry>): AuditEntry => ({ actor: 'ada', action: 'PUT /api/v1/admin/settings', status_code: 200, occurred_at: '2026-12-13T10:00:00Z', ...patch })

describe('the audit list', () => {
  it('names the kind of change and drops the shared prefix', () => {
    expect(actionKind('POST /api/v1/admin/users')).toBe('create')
    expect(actionKind('PATCH /api/v1/admin/users/{id}')).toBe('change')
    expect(actionKind('DELETE /api/v1/admin/teams/{id}')).toBe('delete')
    expect(actionKind('POST /api/v1/auth/login')).toBe('signin')
    expect(actionKind('incident.declare')).toBe('other')
    expect(actionPath('PUT /api/v1/admin/settings')).toBe('/admin/settings')
    expect(actionPath('auth.login')).toBe('auth.login')
  })

  it('groups consecutive rows by the reader’s day', () => {
    setClock({ timeZone: 'utc' })
    const groups = groupByDay([entry({ occurred_at: '2026-12-13T23:00:00Z' }), entry({ occurred_at: '2026-12-13T01:00:00Z' }), entry({ occurred_at: '2026-12-12T22:00:00Z' })])
    expect(groups.map((group) => group.entries.length)).toEqual([2, 1])
  })

  it('writes a CSV a spreadsheet opens safely', () => {
    const csv = auditCSV([entry({ actor: 'O"Neil, Ada', user_agent: '=HYPERLINK("x")', metadata: { reason: 'locked' } })])
    const [header, row] = csv.trim().split('\r\n')
    expect(header).toBe('occurred_at,actor,action,target_kind,target_id,status_code,ip,user_agent,metadata')
    expect(row).toBe('2026-12-13T10:00:00Z,"O""Neil, Ada",PUT /api/v1/admin/settings,,,200,,"\'=HYPERLINK(""x"")","{""reason"":""locked""}"')
  })
})
