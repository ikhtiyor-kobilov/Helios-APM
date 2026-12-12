import { useState } from 'react'

import { useT } from '../i18n/I18nProvider'
import { notifyState, setOptedIn } from '../shell/desktopNotify'
import type { NotifyState } from '../shell/desktopNotify'

/*
 * The switch for desktop notifications, on the account page. Each state that
 * cannot be switched on says why, and what would change it: the usual one
 * here is a console opened over plain HTTP.
 */
export function DesktopNotifications() {
  const t = useT()
  const [state, setState] = useState<NotifyState>(() => notifyState())

  const turnOn = async () => {
    const permission = await Notification.requestPermission()
    if (permission === 'granted') setOptedIn(true)
    setState(notifyState())
  }
  const turnOff = () => {
    setOptedIn(false)
    setState(notifyState())
  }

  return (
    <div className="admin-panel">
      <h2 className="account-page-heading">{t('desktop.title')}</h2>
      <p className="admin-note">{t(`desktop.state.${state}`)}</p>
      {state === 'off' && (
        <button type="button" className="button button-primary" onClick={turnOn}>
          {t('desktop.turnOn')}
        </button>
      )}
      {state === 'on' && (
        <button type="button" className="button" onClick={turnOff}>
          {t('desktop.turnOff')}
        </button>
      )}
    </div>
  )
}
