// First, before anything that brings a stylesheet of its own. CSS is emitted
// in import order, and global.css below App put the base layer after the
// shell's and the controls' own rules: at equal specificity the base won, and
// its :focus-visible radius squared off every rounded control that took focus.
import './styles/global.css'
// The three faces, bundled (woff2, no font CDN). Before any component, so a
// first paint never measures text in the fallback and reflows when they land.
import '@fontsource-variable/golos-text/wght.css'
import '@fontsource-variable/unbounded/wght.css'
import '@fontsource-variable/martian-mono/wdth.css'

import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'

import { App } from './App'
import { loadCatalog } from './i18n/catalogs'
import { preferredLocale } from './i18n/I18nProvider'
import { ErrorBoundary } from './ui/ErrorBoundary'

const container = document.getElementById('root')
if (!container) throw new Error('console: index.html is missing #root')

// The reader's language before the first render: a chunk from the same origin,
// and the difference between the console opening in Uzbek and opening in
// English for a moment first.
await loadCatalog(preferredLocale())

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
