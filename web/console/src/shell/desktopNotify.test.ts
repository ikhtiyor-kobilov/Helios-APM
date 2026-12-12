import { afterEach, describe, expect, it } from 'vitest'

import { freshIncidents, isQuiet, notifyState, optedIn, setOptedIn, shouldAnnounce } from './desktopNotify'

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

describe('which incidents pop up', () => {
  const at = (h: number, m = 0) => new Date(2026, 11, 13, h, m)

  it('keeps quiet hours, across midnight too', () => {
    expect(isQuiet('22:00', '07:00', at(23))).toBe(true)
    expect(isQuiet('22:00', '07:00', at(6, 59))).toBe(true)
    expect(isQuiet('22:00', '07:00', at(7))).toBe(false)
    expect(isQuiet('12:00', '13:00', at(12, 30))).toBe(true)
    expect(isQuiet('12:00', '12:00', at(12))).toBe(false)
    expect(isQuiet(undefined, undefined, at(3))).toBe(false)
  })

  it('stays silent below the chosen severity', () => {
    const prefs = { notify_min_severity: 'warning' }
    expect(shouldAnnounce('info', prefs, at(10))).toBe(false)
    expect(shouldAnnounce('warning', prefs, at(10))).toBe(true)
    expect(shouldAnnounce('critical', prefs, at(10))).toBe(true)
    expect(shouldAnnounce('something-new', prefs, at(10))).toBe(true)
    expect(shouldAnnounce('critical', { quiet_from: '09:00', quiet_to: '11:00' }, at(10))).toBe(false)
  })
})
