export const API_BASE = '/api/v1'

/* --- transport ------------------------------------------------------------ */

/** The name of the event dispatched when the API says the session is over.
 *
 *  Any call can be the one that discovers it, so the discovery is broadcast
 *  rather than returned: a provider listens once instead of every caller
 *  having to handle a 401 it did not ask about. */
export const SESSION_ENDED_EVENT = 'helios:session-ended'

/** Reads the double-submit CSRF token the server set at login.
 *
 *  It is a readable cookie on purpose: this page can read it and a page on
 *  another origin cannot, which is the whole of the scheme. */
export function csrfToken(): string {
  for (const part of document.cookie.split(';')) {
    const [name, ...rest] = part.trim().split('=')
    if (name === 'helios_csrf') return decodeURIComponent(rest.join('='))
  }
  return ''
}

/** An error the API described, carrying the code it chose. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  /** The server's id for the request, so a reported error can be found in
   *  its log. Empty from a server that does not send one. */
  readonly requestId: string

  constructor(status: number, code: string, message: string, requestId = '') {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

/** An array is the parameter repeated: `service=a&service=b`. */
export type QueryValue = string | number | undefined | null | readonly string[]

/** Builds a query string, dropping anything unset. An empty parameter is not
 *  the same as an absent one to the API: `status=` would be a filter. */
export function buildQuery(params: Record<string, QueryValue>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    if (typeof value === 'object') {
      for (const each of value) if (each !== '') search.append(key, each)
      continue
    }
    search.set(key, String(value))
  }
  const query = search.toString()
  return query ? `?${query}` : ''
}

export interface RequestOptions {
  signal?: AbortSignal
  params?: Record<string, QueryValue>
}

/** The name of the event dispatched when the API stops or starts answering.
 *  Its detail is a ConnectionState. Sent on the change only, not per call. */
export const CONNECTION_EVENT = 'helios:connection'

export interface ConnectionState {
  down: boolean
  /** When an answer last arrived, in epoch ms: the age of what is on screen. */
  lastHeard: number
}

/** Past the API's own write timeout (60s) nothing is coming: the server has
 *  already given up, and a spinner that keeps turning says otherwise. */
export const REQUEST_TIMEOUT_MS = 60_000

let connection: ConnectionState = { down: false, lastHeard: Date.now() }

export function connectionState(): ConnectionState {
  return connection
}

function heard(ok: boolean) {
  const was = connection.down
  connection = { down: !ok, lastHeard: ok ? Date.now() : connection.lastHeard }
  if (was !== connection.down) window.dispatchEvent(new CustomEvent(CONNECTION_EVENT, { detail: connection }))
}

/** Performs one request and decodes it, turning the API's error envelope into
 *  an ApiError so callers never have to look at two failure shapes. A request
 *  that never answers becomes one too — `timeout` or `network` — so a page
 *  shows its error and retry instead of loading forever. */
async function send<T>(url: string, init: RequestInit): Promise<T> {
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS)
  const signal = init.signal ? AbortSignal.any([init.signal, timeout]) : timeout
  let response: Response
  let body: unknown
  try {
    response = await fetch(url, { credentials: 'same-origin', ...init, signal })
    // 204 is the answer to every write that has nothing to say. Asking it for
    // JSON would throw on an empty body.
    body = response.status === 204 ? null : await response.json().catch(() => null)
  } catch (failure) {
    // The caller's own abort is not a failure: it asked a newer question.
    if (init.signal?.aborted) throw failure
    heard(false)
    if (timeout.aborted) throw new ApiError(0, 'timeout', 'The server did not answer in time.')
    throw new ApiError(0, 'network', 'The server could not be reached.')
  }
  // The console's nginx answers these when the API behind it is down.
  heard(![502, 503, 504].includes(response.status))

  if (!response.ok) {
    const envelope = body as { error?: { code?: string; message?: string; request_id?: string } } | null
    if (response.status === 401) {
      // The credential is gone, whichever call happened to find out.
      window.dispatchEvent(new CustomEvent(SESSION_ENDED_EVENT))
    }
    throw new ApiError(
      response.status,
      envelope?.error?.code ?? 'unknown',
      envelope?.error?.message ?? `${response.status} ${response.statusText}`,
      envelope?.error?.request_id ?? response.headers?.get?.('X-Request-ID') ?? '',
    )
  }
  return body as T
}

/** Headers for a request that changes something.
 *
 *  The CSRF token goes only on these: a GET carries no side effect worth
 *  forging, and the server does not ask for one. */
function writeHeaders(): HeadersInit {
  return {
    Accept: 'application/json',
    'Content-Type': 'application/json',
    'X-Helios-CSRF': csrfToken(),
  }
}

export function apiGet<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const url = `${API_BASE}${path}${buildQuery(options.params ?? {})}`
  return send<T>(url, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

/** Performs one POST with a JSON body. Only the analysis endpoints take one:
 *  a question with a window, a metric and a set of bounds does not fit in a
 *  path, and it is not a resource to GET. */
export function apiPost<T>(path: string, body: unknown, options: RequestOptions = {}): Promise<T> {
  const url = `${API_BASE}${path}${buildQuery(options.params ?? {})}`
  return send<T>(url, {
    method: 'POST',
    headers: writeHeaders(),
    body: JSON.stringify(body),
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

export function apiPatch<T>(path: string, body: unknown): Promise<T> {
  return send<T>(`${API_BASE}${path}`, {
    method: 'PATCH',
    headers: writeHeaders(),
    body: JSON.stringify(body),
  })
}

/** PUT is a full replacement, which is what the admin screens send: they edit a
 *  form they loaded a moment earlier, and a partial update of a document with
 *  nested fields is where two editors quietly overwrite each other. */
export function apiPut<T>(path: string, body: unknown): Promise<T> {
  return send<T>(`${API_BASE}${path}`, {
    method: 'PUT',
    headers: writeHeaders(),
    body: JSON.stringify(body),
  })
}

export function apiDelete<T>(path: string): Promise<T> {
  return send<T>(`${API_BASE}${path}`, { method: 'DELETE', headers: writeHeaders() })
}
