// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import {
  accounts,
  clearTokens,
  getAccessToken,
  logout,
  park,
  refresh,
  remember,
  setTokens,
  signedIn,
  switchTo,
} from './auth'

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
  clearTokens()
  vi.restoreAllMocks()
  assign.mockReset()
  vi.stubGlobal('location', { ...window.location, assign })
})

afterEach(() => {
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

test('accounts set aside wait with their sessions, to be switched back to', () => {
  setTokens(tokens(1))
  remember(me('ada'))
  park()
  expect(signedIn.value).toBe(false)
  setTokens(tokens(2))
  remember(me('bob'))

  expect(accounts.value.map((a) => [a.id, a.refresh])).toEqual([
    ['ada', 'refresh-1'],
    ['bob', undefined],
  ])

  switchTo('ada', '/workspaces')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-1')
  expect(localStorage.getItem('idekube.account')).toBe('ada')
  expect(accounts.value.find((a) => a.id === 'bob')?.refresh).toBe('refresh-2')
  expect(assign).toHaveBeenCalledWith('/workspaces')
})

test('signing out of an impersonation comes back to whoever acted', async () => {
  vi.spyOn(globalThis, 'fetch').mockImplementation(() => respond(200, {}))
  setTokens(tokens(1))
  remember(me('ada'))
  park()
  setTokens(tokens(2))
  remember(me('cleo'))
  park()
  setTokens(tokens(3))
  remember(me('bob', 'cleo'))

  await logout()

  expect(localStorage.getItem('idekube.account')).toBe('cleo')
  expect(localStorage.getItem('idekube.refresh')).toBe('refresh-2')
  expect(accounts.value.map((a) => a.id)).toEqual(['ada', 'cleo'])
})
