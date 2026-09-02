import { Outlet } from 'react-router'

import { Sidebar } from './Sidebar'
import { TopBar } from './TopBar'
import './shell.css'

export function AppShell() {
  return (
    <div className="shell">
      <TopBar />
      <Sidebar />
      <main className="shell-main" id="content">
        <Outlet />
      </main>
    </div>
  )
}
