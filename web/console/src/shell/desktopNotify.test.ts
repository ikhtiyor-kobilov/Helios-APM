import { afterEach, describe, expect, it } from 'vitest'

import { freshIncidents, notifyState, optedIn, setOptedIn } from './desktopNotify'

afterEach(() => window.localStorage.clear())

function fakeWindow(secure: boolean, permission?: NotificationPermission) {
  return {
    isSecureContext: secure,
    Notification: permission ? { permission } : undefined,
    localStorage: window.localStorage,
  } as unknown as Window & typeof globalThis
}

describe('notifyState', () => {
  it('says why it cannot work before anything else', () => {
    expect(notifyState(fakeWindow(false, 'granted'))).toBe('insecure')
    expect(notifyState(fakeWindow(true))).toBe('unsupported')
    expect(notifyState(fakeWindow(true, 'denied'))).toBe('denied')
  })

  it('is on only with both the permission and the opt-in', () => {
    expect(notifyState(fakeWindow(true, 'granted'))).toBe('off')
    setOptedIn(true)
    expect(optedIn()).toBe(true)
    expect(notifyState(fakeWindow(true, 'granted'))).toBe('on')
    expect(notifyState(fakeWindow(true, 'default'))).toBe('off')
    setOptedIn(false)
    expect(notifyState(fakeWindow(true, 'granted'))).toBe('off')
  })
})

describe('freshIncidents', () => {
  it('announces nothing on the first answer, then only the new ones', () => {
    expect(freshIncidents(null, [{ id: 1 }])).toEqual([])
    expect(freshIncidents(new Set([1]), [{ id: 1 }, { id: 2 }])).toEqual([{ id: 2 }])
    expect(freshIncidents(new Set([1, 2]), [])).toEqual([])
  })
})
