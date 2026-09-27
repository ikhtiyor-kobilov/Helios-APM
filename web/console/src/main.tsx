// First, before anything that brings a stylesheet of its own. CSS is emitted
// in import order, and global.css below App put the base layer after the
// shell's and the controls' own rules: at equal specificity the base won, and
// its :focus-visible radius squared off every rounded control that took focus.
import './styles/global.css'

import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'

import { App } from './App'
import { ErrorBoundary } from './ui/ErrorBoundary'

const container = document.getElementById('root')
if (!container) throw new Error('console: index.html is missing #root')

createRoot(container).render(
  <StrictMode>
    <BrowserRouter>
      {/* The outermost catch. Everything below has its own, closer boundary;
          this one exists so that a throw in the shell itself — the top bar, the
          auth provider, the router — still leaves a message on the screen
          instead of an empty document. */}
      <ErrorBoundary whatKey="boundary.what.console">
        <App />
      </ErrorBoundary>
    </BrowserRouter>
  </StrictMode>,
)
