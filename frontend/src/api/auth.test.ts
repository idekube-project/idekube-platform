// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import {
  accounts,
  activeAccount,
  clearTokens,
  getAccessToken,
  logout,
  onSessionReset,
  park,
  refresh,
  remember,
  removeAccount,
  resetSessionState,
  resumeAccount,
  sessionRestoreError,
  setTokens,
  signedIn,
  signInAs,
  switchTo,
} from './auth'
import { ApiError, api, unwrap } from './client'
import { call, sidecar } from './sidecar'
import { confirm, confirmRequest } from '@/composables/confirm'
import {
  isReauthCancelled,
  ReauthCancelledError,
  reauthenticated,
  reauthRequest,
} from '@/composables/reauth'

const jwtFor = (sub: string) => {
  const b64 = (obj: unknown) =>
    btoa(JSON.stringify(obj)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return `${b64({ alg: 'HS256', typ: 'JWT' })}.${b64({ sub })}.sig`
}

const tokens = (n: number) => ({
  access_token: `access-${n}`,
  refresh_token: `refresh-${n}`,
  expires_in: 900,
  token_type: 'bearer',
})

const respond = (status: number, body: unknown) =>
  Promise.resolve(new Response(JSON.stringify(body), { status }))

const me = (id: string, impersonator?: string) =>
  ({
    id,
    username: id,
    display_name: '',
    avatar_url: null,
    impersonator: impersonator ? { id: impersonator, username: impersonator, until: '' } : null,
  }) as unknown as Parameters<typeof remember>[0]

const assign = vi.fn()

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  clearTokens()
  vi.restoreAllMocks()
  assign.mockReset()
  vi.stubGlobal('location', { ...window.location, assign })
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

test('concurrent refreshes share one rotation', async () => {
  setTokens(tokens(1))
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(200, tokens(2)))

  const results = await Promise.all([refresh(), refresh(), refresh()])

  expect(results).toEqual([true, true, true])
  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(JSON.parse(String(fetchMock.mock.calls[0]![1]!.body))).toEqual({
    refresh_token: 'refresh-1',
  })
  expect(getAccessToken()).toBe('access-2')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-2')
})

test('a later refresh uses the rotated token', async () => {
  setTokens(tokens(1))
  const fetchMock = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementationOnce(() => respond(200, tokens(2)))
    .mockImplementationOnce(() => respond(200, tokens(3)))

  await refresh()
  await refresh()

  expect(JSON.parse(String(fetchMock.mock.calls[1]![1]!.body))).toEqual({
    refresh_token: 'refresh-2',
  })
  expect(getAccessToken()).toBe('access-3')
})

test('a rejected refresh token signs the user out', async () => {
  setTokens(tokens(1))
  vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
    respond(401, { code: 'invalid_token', message: '' }),
  )

  expect(await refresh()).toBe(false)
  expect(signedIn.value).toBe(false)
  expect(localStorage.getItem('idekube.refresh')).toBeNull()
})

test('a network failure keeps the refresh token for the next attempt', async () => {
  setTokens(tokens(1))
  vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('offline'))

  expect(await refresh()).toBe(false)
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')
})

test('without a stored token nothing is requested', async () => {
  const fetchMock = vi.spyOn(globalThis, 'fetch')

  expect(await refresh()).toBe(false)
  expect(fetchMock).not.toHaveBeenCalled()
})

test('a rotation that ends after signing out does not sign back in', async () => {
  setTokens(tokens(1))
  let answer!: (response: Response) => void
  vi.spyOn(globalThis, 'fetch').mockImplementation(
    () => new Promise<Response>((resolve) => (answer = resolve)),
  )

  const rotating = refresh()
  await vi.waitFor(() => expect(answer).toBeDefined())
  clearTokens()
  answer(new Response(JSON.stringify(tokens(2)), { status: 200 }))

  expect(await rotating).toBe(false)
  expect(signedIn.value).toBe(false)
  expect(getAccessToken()).toBeNull()
  expect(localStorage.getItem('idekube.refresh')).toBeNull()
})

test('a missing refresh token signs the tab out', async () => {
  setTokens(tokens(1))
  localStorage.removeItem('idekube.refresh')

  expect(await refresh()).toBe(false)
  expect(signedIn.value).toBe(false)
  expect(getAccessToken()).toBeNull()
})

test('another tab signing out signs this one out', () => {
  setTokens(tokens(1))
  localStorage.removeItem('idekube.refresh')
  window.dispatchEvent(new StorageEvent('storage', { key: 'idekube.refresh', newValue: null }))

  expect(signedIn.value).toBe(false)
  expect(getAccessToken()).toBeNull()
})

test('accounts set aside wait with their sessions, to be switched back to', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  await park()
  expect(signedIn.value).toBe(false)
  setTokens(tokens(2))
  remember(me('bob'))

  expect(accounts.value.map((a) => [a.id, a.refresh])).toEqual([
    ['ada', 'refresh-1'],
    ['bob', undefined],
  ])

  await switchTo('ada', '/workspaces')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')
  expect(localStorage.getItem('idekube.account')).toBe('ada')
  expect(accounts.value.find((a) => a.id === 'bob')?.refresh).toBe('refresh-2')
  expect(assign).toHaveBeenCalledWith('/workspaces')
})

test('signing out of an impersonation comes back to whoever acted', async () => {
  vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(200, {}))
  setTokens(tokens(1))
  remember(me('ada'))
  await park()
  setTokens(tokens(2))
  remember(me('cleo'))
  await park()
  setTokens(tokens(3))
  remember(me('bob', 'cleo'))

  await logout()

  expect(localStorage.getItem('idekube.account')).toBe('cleo')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-2')
  expect(accounts.value.map((a) => a.id)).toEqual(['ada', 'cleo'])
})

test('park waits for an in-flight refresh and keeps the rotated refresh token', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  let answer!: (response: Response) => void
  vi.spyOn(globalThis, 'fetch').mockImplementation(
    () => new Promise<Response>((resolve) => (answer = resolve)),
  )

  const rotating = refresh()
  await vi.waitFor(() => expect(answer).toBeDefined())
  const parking = park()

  // While refresh is still in flight, park has not cleared the active session yet.
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')

  answer(new Response(JSON.stringify(tokens(2)), { status: 200 }))
  await Promise.all([rotating, parking])

  expect(signedIn.value).toBe(false)
  expect(localStorage.getItem('idekube.refresh')).toBeNull()
  expect(accounts.value.find((a) => a.id === 'ada')?.refresh).toBe('refresh-2')
})

test('switchTo waits for an in-flight refresh and parks the rotated token', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  await park()
  setTokens(tokens(2))
  remember(me('bob'))

  let answer!: (response: Response) => void
  vi.spyOn(globalThis, 'fetch').mockImplementation(
    () => new Promise<Response>((resolve) => (answer = resolve)),
  )

  const rotating = refresh()
  await vi.waitFor(() => expect(answer).toBeDefined())
  const switching = switchTo('ada', '/workspaces')

  answer(new Response(JSON.stringify(tokens(3)), { status: 200 }))
  await Promise.all([rotating, switching])

  expect(localStorage.getItem('idekube.account')).toBe('ada')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')
  expect(accounts.value.find((a) => a.id === 'bob')?.refresh).toBe('refresh-3')
  expect(assign).toHaveBeenCalledWith('/workspaces')
})

test('signInAs waits for an in-flight refresh and parks the rotated token', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  let answer!: (response: Response) => void
  vi.spyOn(globalThis, 'fetch').mockImplementation(
    () => new Promise<Response>((resolve) => (answer = resolve)),
  )

  const rotating = refresh()
  await vi.waitFor(() => expect(answer).toBeDefined())
  const signingIn = signInAs(tokens(9), '/target')

  answer(new Response(JSON.stringify(tokens(2)), { status: 200 }))
  await Promise.all([rotating, signingIn])

  expect(accounts.value.find((a) => a.id === 'ada')?.refresh).toBe('refresh-2')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-9')
  expect(assign).toHaveBeenCalledWith('/target')
})

test('park and switchTo acquire navigator.locks when available', async () => {
  const lockOrder: string[] = []
  let held = Promise.resolve()
  const request = vi.fn(<T>(_name: string, fn: () => Promise<T>): Promise<T> => {
    const run = held.then(() => {
      lockOrder.push('acquire')
      return fn().finally(() => lockOrder.push('release'))
    })
    held = run.then(
      () => undefined,
      () => undefined,
    )
    return run
  })
  Object.defineProperty(navigator, 'locks', {
    value: { request },
    configurable: true,
  })
  try {
    setTokens(tokens(1))
    remember(me('ada'))
    await park()
    setTokens(tokens(2))
    remember(me('bob'))
    await switchTo('ada')
    expect(request).toHaveBeenCalledTimes(2)
    expect(request).toHaveBeenCalledWith('idekube.refresh', expect.any(Function))
    expect(lockOrder).toEqual(['acquire', 'release', 'acquire', 'release'])
  } finally {
    Object.defineProperty(navigator, 'locks', {
      value: undefined,
      configurable: true,
    })
  }
})

test.each([400, 403, 404, 408, 429, 500, 503])(
  'HTTP %i during refresh keeps the refresh token and marks restore error',
  async (status) => {
    setTokens(tokens(1))
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(status, { code: 'busy' }))

    expect(await refresh()).toBe(false)
    expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')
    expect(sessionRestoreError.value).toBe(true)
  },
)

test('a 401 during refresh retries once when another tab already rotated REFRESH_KEY', async () => {
  setTokens(tokens(1))
  const fetchMock = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementationOnce(async () => {
      // Simulate another tab rotating R1 -> R2 past the grace window while R1 was in flight.
      localStorage.setItem('idekube.refresh', 'refresh-2')
      return new Response(JSON.stringify({ code: 'invalid_token' }), { status: 401 })
    })
    .mockImplementationOnce(() => respond(200, tokens(3)))

  expect(await refresh()).toBe(true)
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(JSON.parse(String(fetchMock.mock.calls[1]![1]!.body))).toEqual({
    refresh_token: 'refresh-2',
  })
  expect(getAccessToken()).toBe('access-3')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-3')
})

test('3-step chain rotation retries once with the newest token instead of failing', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  const fetchMock = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementationOnce(async () => {
      // Another tab rotated R1 -> R2 -> R3 while our R1 returned R2 from grace window.
      localStorage.setItem('idekube.refresh', 'refresh-3')
      return new Response(JSON.stringify(tokens(2)), { status: 200 })
    })
    .mockImplementationOnce(() => respond(200, tokens(4)))

  expect(await refresh()).toBe(true)
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(JSON.parse(String(fetchMock.mock.calls[1]![1]!.body))).toEqual({
    refresh_token: 'refresh-3',
  })
  expect(getAccessToken()).toBe('access-4')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-4')
})

test('caches access token in sessionStorage and clears it on clearTokens', () => {
  setTokens({ ...tokens(1), access_token: jwtFor('ada') })
  expect(sessionStorage.getItem('idekube.access')).toContain(jwtFor('ada'))
  expect(activeAccount.value).toBe('ada')

  clearTokens()
  expect(sessionStorage.getItem('idekube.access')).toBeNull()
})

test('schedules a proactive refresh before the access token expires', async () => {
  vi.useFakeTimers()
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(200, tokens(2)))
  setTokens({ ...tokens(1), expires_in: 90 })

  // 90s TTL -> 30s lead -> refreshes around 60s.
  await vi.advanceTimersByTimeAsync(60_000)

  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(getAccessToken()).toBe('access-2')
})

test('park before remember() preserves the refresh token instead of dropping it', async () => {
  setTokens({ ...tokens(1), access_token: jwtFor('ada') })
  await park()

  expect(signedIn.value).toBe(false)
  expect(accounts.value.find((a) => a.id === 'ada')?.refresh).toBe('refresh-1')
})

test('another tab parking the active account does not knock this tab out', () => {
  setTokens(tokens(1))
  remember(me('ada'))
  // Simulate Tab 2 parking ada (saving refresh in ACCOUNTS_KEY, then removing REFRESH_KEY).
  localStorage.setItem(
    'idekube.accounts',
    JSON.stringify([{ id: 'ada', username: 'ada', name: 'ada', refresh: 'refresh-1' }]),
  )
  localStorage.removeItem('idekube.refresh')
  window.dispatchEvent(new StorageEvent('storage', { key: 'idekube.refresh', newValue: null }))

  expect(signedIn.value).toBe(true)
  expect(getAccessToken()).toBe('access-1')
})

test('signInAs updates ACCOUNT_KEY from JWT subject and resets team selection', async () => {
  setTokens({ ...tokens(1), access_token: jwtFor('ada') })
  remember(me('ada'))
  localStorage.setItem('idekube.team', 'ada-team')

  await signInAs({ ...tokens(2), access_token: jwtFor('bob') }, '/')

  expect(localStorage.getItem('idekube.account')).toBe('bob')
  expect(activeAccount.value).toBe('bob')
  expect(localStorage.getItem('idekube.team')).toBeNull()
  expect(accounts.value.find((a) => a.id === 'ada')?.refresh).toBe('refresh-1')
})

test('resumeAccount reports expired parked sessions and removes them', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  await park()
  vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
    respond(401, { code: 'invalid_token', message: '' }),
  )

  expect(await resumeAccount('ada')).toBe('expired')
  expect(accounts.value).toEqual([])
})

test('resumeAccount preserves parked account on transient error', async () => {
  setTokens(tokens(1))
  remember(me('ada'))
  await park()
  vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('offline'))

  expect(await resumeAccount('ada')).toBe('error')
  expect(accounts.value.find((a) => a.id === 'ada')?.refresh).toBe('refresh-1')
})

test('removeAccount removes a parked account and revokes its refresh token', async () => {
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(200, {}))
  setTokens(tokens(1))
  remember(me('ada'))
  await park()

  await removeAccount('ada')

  expect(accounts.value).toEqual([])
  expect(fetchMock).toHaveBeenCalledWith(
    '/v1/auth/logout',
    expect.objectContaining({ method: 'POST' }),
  )
})

test('resetSessionState runs listeners and dismisses open confirm and reauth dialogs', async () => {
  const listener = vi.fn()
  const off = onSessionReset(listener)
  localStorage.setItem('idekube.team', 'team-a')

  const confirmPromise = confirm({ title: 'T', body: 'B', action: 'OK' })
  const reauthPromise = reauthenticated(async () => {
    throw new ApiError('reauth_required', 'confirm', 403)
  })
  await vi.waitFor(() => expect(reauthRequest.value).toBeDefined())
  expect(confirmRequest.value).toBeDefined()

  resetSessionState()

  expect(listener).toHaveBeenCalledTimes(1)
  expect(localStorage.getItem('idekube.team')).toBeNull()
  expect(confirmRequest.value).toBeUndefined()
  expect(reauthRequest.value).toBeUndefined()
  expect(await confirmPromise).toBe(false)
  await expect(reauthPromise).rejects.toSatisfy(
    (err: unknown) => err instanceof ReauthCancelledError && isReauthCancelled(err),
  )
  off()
})

test('client refreshes expired token on /v1/auth/confirm and /v1/auth/device/{code} but not on wrong_password or /v1/auth/login', async () => {
  setTokens(tokens(1))
  let confirmCalls = 0
  let deviceCalls = 0
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const rawUrl =
      typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    const method = (input instanceof Request ? input.method : (init?.method ?? 'GET')).toUpperCase()
    const path = new URL(rawUrl, 'http://localhost').pathname
    if (path === '/v1/auth/refresh') return respond(200, tokens(2))
    if (path === '/v1/auth/confirm' && method === 'GET') {
      confirmCalls += 1
      if (confirmCalls === 1) {
        return new Response(JSON.stringify({ code: 'invalid_token', message: 'expired' }), {
          status: 401,
          headers: { 'content-type': 'application/json' },
        })
      }
      return new Response(JSON.stringify({ methods: ['password'], until: null }), {
        status: 200,
        headers: { 'content-type': 'application/json' },
      })
    }
    if (path === '/v1/auth/device/ABCD-EFGH' && method === 'GET') {
      deviceCalls += 1
      if (deviceCalls === 1) {
        return new Response(JSON.stringify({ code: 'invalid_token', message: 'expired' }), {
          status: 401,
          headers: { 'content-type': 'application/json' },
        })
      }
      return new Response(
        JSON.stringify({
          user_code: 'ABCD-EFGH',
          name: 'cli',
          scopes: [],
          client_ip: '127.0.0.1',
          expires_at: new Date().toISOString(),
        }),
        { status: 200, headers: { 'content-type': 'application/json' } },
      )
    }
    if (path === '/v1/auth/confirm' && method === 'POST') {
      return new Response(JSON.stringify({ code: 'wrong_password', message: 'wrong' }), {
        status: 401,
        headers: { 'content-type': 'application/json' },
      })
    }
    if (path === '/v1/auth/login') {
      return new Response(JSON.stringify({ code: 'invalid_credentials', message: 'bad' }), {
        status: 401,
        headers: { 'content-type': 'application/json' },
      })
    }
    return new Response(null, { status: 404 })
  })

  const options = await unwrap(api.GET('/v1/auth/confirm'))
  expect(options.methods).toEqual(['password'])
  expect(confirmCalls).toBe(2)

  const device = await unwrap(
    api.GET('/v1/auth/device/{user_code}', { params: { path: { user_code: 'ABCD-EFGH' } } }),
  )
  expect(device.user_code).toBe('ABCD-EFGH')
  expect(deviceCalls).toBe(2)

  // A 401 wrong_password on POST /v1/auth/confirm must NOT trigger a refresh or retry.
  fetchMock.mockClear()
  await expect(
    unwrap(api.POST('/v1/auth/confirm', { body: { method: 'password', password: 'bad' } })),
  ).rejects.toMatchObject({ code: 'wrong_password', status: 401 })
  expect(fetchMock).toHaveBeenCalledTimes(1)

  // Public /v1/auth/login must NOT trigger a refresh.
  fetchMock.mockClear()
  await expect(
    unwrap(api.POST('/v1/auth/login', { body: { username: 'a', password: 'b' } })),
  ).rejects.toMatchObject({ code: 'invalid_credentials', status: 401 })
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

test('unwrap preserves validation details and maps non-JSON HTTP/2 statuses to explicit codes', async () => {
  vi.spyOn(globalThis, 'fetch')
    .mockImplementationOnce(
      async () =>
        new Response(
          JSON.stringify({
            code: 'invalid',
            message: 'body.template_id: invalid UUID',
            details: [{ location: 'body.template_id', message: 'invalid UUID' }],
          }),
          { status: 422, headers: { 'content-type': 'application/json' } },
        ),
    )
    .mockImplementationOnce(
      async () =>
        new Response('<html>502 Bad Gateway</html>', {
          status: 502,
          statusText: '',
          headers: { 'content-type': 'text/html' },
        }),
    )

  await expect(unwrap(api.GET('/v1/meta'))).rejects.toMatchObject({
    code: 'invalid',
    status: 422,
    details: [{ location: 'body.template_id', message: 'invalid UUID' }],
  })

  await expect(unwrap(api.GET('/v1/meta'))).rejects.toMatchObject({
    code: 'unavailable',
    status: 502,
    message: 'HTTP 502',
  })
})

test('sidecar evicts token on HTTP 401 and retries once, and clears held tokens on session reset', async () => {
  let tokenNum = 0
  let fileAttempts = 0
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const req = input as Request
    const url = new URL(req.url, 'http://localhost')
    if (url.pathname.endsWith('/token')) {
      tokenNum += 1
      return new Response(
        JSON.stringify({
          token: `ws-tok-${tokenNum}`,
          url: 'https://ws.example.test',
          expires_at: new Date(Date.now() + 900_000).toISOString(),
        }),
        { status: 200, headers: { 'content-type': 'application/json' } },
      )
    }
    if (url.pathname === '/.idekube/api/files') {
      fileAttempts += 1
      if (fileAttempts === 1) {
        expect(req.headers.get('X-Idekube-Token')).toBe('ws-tok-1')
        return new Response(JSON.stringify({ detail: 'expired' }), { status: 401 })
      }
      expect(req.headers.get('X-Idekube-Token')).toBe('ws-tok-2')
      return new Response(JSON.stringify({ path: '/', entries: [] }), {
        status: 200,
        headers: { 'content-type': 'application/json' },
      })
    }
    return new Response(null, { status: 404 })
  })

  const { client } = await sidecar('ws-1')
  const listing = await call(
    client.GET('/.idekube/api/files', { params: { query: { path: '/' } } }),
  )
  expect(listing.path).toBe('/')
  expect(tokenNum).toBe(2)
  expect(fileAttempts).toBe(2)

  // Session reset must evict cached tokens so a new account mints its own.
  resetSessionState()
  await sidecar('ws-1')
  expect(tokenNum).toBe(3)
})

test('a blocked workspace request identifies only the origin without the token or file path', async () => {
  vi.spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(
      Response.json({
        token: 'sensitive',
        url: 'https://ws.example.test',
        expires_at: new Date(Date.now() + 900_000).toISOString(),
      }),
    )
    .mockRejectedValueOnce(new TypeError('Failed to fetch private-path'))
  const { client } = await sidecar('ws-blocked')
  await expect(
    call(client.GET('/.idekube/api/files', { params: { query: { path: '/private-path' } } })),
  ).rejects.toMatchObject({
    code: 'workspace_network',
    message: 'https://ws.example.test',
    status: 0,
  })
})
