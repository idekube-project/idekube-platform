import createClient from 'openapi-fetch'
import { getAccessToken, refresh } from './auth'
import type { components, paths } from './schema'

export type Schemas = components['schemas']

export class ApiError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly status: number,
    /** Seconds the server asks to wait before trying again, if it says. */
    readonly retryAfter?: number,
  ) {
    super(message)
  }

  /** Whether asking again may pass: the server's fault, or too many at once. */
  get passing(): boolean {
    return this.status >= 500 || this.status === 429
  }
}

async function authFetch(request: Request): Promise<Response> {
  const send = () => {
    const attempt = request.clone()
    const token = getAccessToken()
    if (token) attempt.headers.set('authorization', `Bearer ${token}`)
    return fetch(attempt, { signal: request.signal })
  }
  const response = await send()
  const retry = response.status === 401 && !new URL(request.url).pathname.startsWith('/v1/auth/')
  return retry && (await refresh()) ? send() : response
}

function toApiError(body: unknown, response: Response): ApiError {
  const error = (body ?? {}) as Partial<Schemas['ErrorBody']>
  const after = Number(response.headers.get('Retry-After'))
  return new ApiError(
    error.code ?? 'unknown',
    error.message ?? response.statusText,
    response.status,
    after > 0 ? after : undefined,
  )
}

export const api = createClient<paths>({ baseUrl: '/', fetch: authFetch })

export async function unwrap<T>(
  call: Promise<{ data?: T; error?: unknown; response: Response }>,
): Promise<T> {
  const { data, error, response } = await call
  if (response.ok) return data as T
  throw toApiError(error, response)
}
