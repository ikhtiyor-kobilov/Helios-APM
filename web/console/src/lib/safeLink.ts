/*
 * Addresses that came from outside the console, before they become one it
 * opens: a link a pipeline sent with a deploy, and the page to return to after
 * signing in, which anybody can write into a link to the sign-in page.
 */

/** An absolute http or https address, or nothing. `javascript:` from a deploy
 *  would run as whoever clicked it. */
export function webAddress(raw: string): string | undefined {
  try {
    const { protocol } = new URL(raw)
    return protocol === 'https:' || protocol === 'http:' ? raw : undefined
  } catch {
    return undefined
  }
}

/** A path inside this console, or its front page. `//evil.example`,
 *  `/\\evil.example` and a whole address all leave the site, and a page that
 *  looks like this one is what somebody who just typed a password would meet. */
export function pathHere(raw: string | null, origin: string = window.location.origin): string {
  if (!raw?.startsWith('/')) return '/'
  try {
    const url = new URL(raw, origin)
    return url.origin === origin ? url.pathname + url.search + url.hash : '/'
  } catch {
    return '/'
  }
}
