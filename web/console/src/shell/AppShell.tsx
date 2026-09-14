import { Outlet } from 'react-router'

import { CommandPalette } from './CommandPalette'
import { Sidebar } from './Sidebar'
import { Tour } from './Tour'
import { SkipLink } from './SkipLink'
import { TopBar } from './TopBar'
import './shell.css'

export function AppShell() {
  return (
    <div className="shell">
      {/* First in the document, because that is the only place a skip link is
          any use. */}
      <SkipLink />
      <TopBar />
      {/* Mounted at the shell so Ctrl-K works on every page, including the
          ones that render their own full-screen views. */}
      <CommandPalette />
      {/* Shown once per browser, and never on the login screen: it is mounted
          inside the shell, which only renders for somebody already signed in. */}
      <Tour />
      <Sidebar />
      {/* tabIndex -1 so the skip link has something to move the focus to: a
          <main> is not focusable on its own. */}
      <main className="shell-main" id="content" tabIndex={-1}>
        <Outlet />
      </main>
    </div>
  )
}
