import { Component } from 'react'
import type { ErrorInfo, ReactNode } from 'react'

import './primitives.css'

/*
 * The one thing a single-page console cannot do is disappear.
 *
 * React unmounts the whole tree when a render throws and nothing catches it,
 * so before this existed one unguarded property read anywhere — a panel
 * reading a field off a body that was not what it expected — replaced the
 * entire console with an empty document. No navigation, no message, nothing to
 * report but "it went white". During an incident that is the worst possible
 * failure mode: the tool you reach for to explain an outage is the thing that
 * stopped working.
 *
 * A boundary is a class because React offers no hook for it; that is the only
 * reason this file is not a function.
 *
 * It is deliberately not a global handler. The boundary is placed at two
 * levels — around the routed page, so the shell and its navigation survive a
 * crash and the operator can leave the broken page, and around the shell
 * itself, so even a crash in the chrome leaves a message rather than a blank
 * screen. A page-level catch that keeps the navigation alive is the difference
 * between a broken view and a broken console.
 */

interface Props {
  children: ReactNode
  /** Changing this clears a caught error. The routed boundary passes the
   *  pathname: a boundary that stays caught across a navigation makes every
   *  later page blank too, which is worse than what it was catching. */
  resetKey?: string
  /** What broke, for the message. "this page" when nothing is passed. */
  what?: string
}

interface State {
  error: Error | null
}

export class ErrorBoundary extends Component<Props, State> {
  override state: State = { error: null }

  static getDerivedStateFromError(error: Error): State {
    return { error }
  }

  override componentDidCatch(error: Error, info: ErrorInfo) {
    // The stack is the only record of where this happened: the fallback shows
    // the message, and a message without a component trace is not something
    // anybody can act on from a screenshot.
    console.error('helios: uncaught render error', error, info.componentStack)
  }

  override componentDidUpdate(previous: Props) {
    if (this.state.error && previous.resetKey !== this.props.resetKey) {
      this.setState({ error: null })
    }
  }

  override render() {
    const { error } = this.state
    if (!error) return this.props.children

    return (
      <div className="state-block state-error" role="alert">
        <p className="state-title">Something in {this.props.what ?? 'this page'} stopped working</p>
        {/* The message, not the stack. An operator reads this; the stack is in
            the console for whoever is asked about it afterwards. */}
        <p className="state-hint">{error.message}</p>
        <p className="state-hint">
          Nothing was lost — this is the console failing to draw, not the data behind it.
        </p>
        <button type="button" className="button" onClick={() => this.setState({ error: null })}>
          Try again
        </button>
      </div>
    )
  }
}
