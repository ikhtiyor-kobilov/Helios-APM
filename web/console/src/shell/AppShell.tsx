import { Outlet } from 'react-router'

import { CommandPalette } from './CommandPalette'
import { Sidebar } from './Sidebar'
import { TopBar } from './TopBar'
import './shell.css'

export function AppShell() {
  return (
    <div className="shell">
      <TopBar />
      {/* Mounted at the shell so Ctrl-K works on every page, including the
          ones that render their own full-screen views. */}
      <CommandPalette />
      <Sidebar />
      <main className="shell-main" id="content">
        <Outlet />
      </main>
    </div>
  )
}
