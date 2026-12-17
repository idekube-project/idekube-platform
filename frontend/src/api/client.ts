import createClient from 'openapi-fetch'
import { getAccessToken, refresh } from './auth'
import type { components, paths } from './schema'

export type Schemas = components['schemas']

export interface ErrorDetail {
  location?: string
  message: string
}

export class ApiError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly status: number,
    /** Seconds the server asks to wait before trying again, if it says. */
    readonly retryAfter?: number,
    /** Per-field validation details, when the server returned them. */
    readonly details?: ErrorDetail[],
    readonly requestId?: string,
  ) {
    super(message)
  }

  /** Whether asking again may pass: the server's fault, or too many at once. */
  get passing(): boolean {
    return this.status >= 500 || this.status === 429
  }
}

export const HTTP_STATUS_CODES: Record<number, string> = {
  400: 'bad_request',
  401: 'unauthorized',
  403: 'forbidden',
  404: 'not_found',
  408: 'timeout',
  409: 'conflict',
  413: 'request_entity_too_large',
  429: 'too_many_requests',
  500: 'internal_error',
  502: 'bad_gateway',
  503: 'service_unavailable',
  504: 'gateway_timeout',
}

function shouldRefreshOn401(pathname: string): boolean {
  if (!pathname.startsWith('/v1/auth/')) return true
  if (pathname === '/v1/auth/confirm' || pathname.startsWith('/v1/auth/confirm/')) return true
  // /v1/auth/device/{user_code}[/approve|/deny] require an authenticated session;
  // /v1/auth/device and /v1/auth/device/token are public device-flow endpoints.
  if (pathname.startsWith('/v1/auth/device/') && pathname !== '/v1/auth/device/token') return true
  return false
}

async function authFetch(request: Request): Promise<Response> {
  const send = () => {
    const attempt = request.clone()
    const token = getAccessToken()
    if (token) attempt.headers.set('authorization', `Bearer ${token}`)
    return fetch(attempt, { signal: request.signal })
  }
  const response = await send()
  if (response.status !== 401) return response
  const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost'
  const pathname = new URL(request.url, origin).pathname
  if (!shouldRefreshOn401(pathname)) return response
  // Authenticated /v1/auth/* endpoints (e.g. /v1/auth/confirm) also return 401 for
  // wrong passwords or MFA codes; only refresh when the bearer token was rejected.
  if (pathname.startsWith('/v1/auth/')) {
    const body = (await response
      .clone()
      .json()
      .catch(() => null)) as { code?: string } | null
    if (body?.code && body.code !== 'invalid_token' && body.code !== 'unauthorized') {
      return response
    }
  }
  return (await refresh()) ? send() : response
}

function toApiError(body: unknown, response: Response): ApiError {
  const error = (body && typeof body === 'object' ? body : {}) as Partial<Schemas['ErrorBody']>
  const after = Number(response.headers.get('Retry-After'))
  const code =
    error.code ||
    HTTP_STATUS_CODES[response.status] ||
    (response.status >= 500 ? 'internal_error' : 'unknown')
  const message = error.message || response.statusText || `HTTP ${response.status}`
  const details = Array.isArray(error.details)
    ? error.details
        .filter((d): d is Schemas['ErrorDetail'] => Boolean(d) && typeof d.message === 'string')
        .map((d) => ({ location: d.location, message: d.message }))
    : undefined
  return new ApiError(
    code,
    message,
    response.status,
    after > 0 ? after : undefined,
    details?.length ? details : undefined,
    response.headers.get('X-Request-ID') ?? undefined,
  )
}

const baseUrl =
  typeof window !== 'undefined' && window.location?.origin && window.location.origin !== 'null'
    ? window.location.origin
    : '/'

export const api = createClient<paths>({ baseUrl, fetch: authFetch })

export async function unwrap<T>(
  call: Promise<{ data?: T; error?: unknown; response: Response }>,
): Promise<T> {
  const { data, error, response } = await call
  if (response.ok) return data as T
  throw toApiError(error, response)
}
