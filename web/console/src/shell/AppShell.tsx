import { Outlet } from 'react-router'

import { CommandPalette } from './CommandPalette'
import { Sidebar } from './Sidebar'
import { Tour } from './Tour'
import { TopBar } from './TopBar'
import './shell.css'

export function AppShell() {
  return (
    <div className="shell">
      <TopBar />
      {/* Mounted at the shell so Ctrl-K works on every page, including the
          ones that render their own full-screen views. */}
      <CommandPalette />
      {/* Shown once per browser, and never on the login screen: it is mounted
          inside the shell, which only renders for somebody already signed in. */}
      <Tour />
      <Sidebar />
      <main className="shell-main" id="content">
        <Outlet />
      </main>
    </div>
  )
}
