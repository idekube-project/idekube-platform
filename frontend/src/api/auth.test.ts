import { beforeEach, expect, test, vi } from 'vitest'
import { clearTokens, getAccessToken, refresh, setTokens, signedIn } from './auth'

const tokens = (n: number) => ({
  access_token: `access-${n}`,
  refresh_token: `refresh-${n}`,
  expires_in: 900,
  token_type: 'bearer',
})

const respond = (status: number, body: unknown) =>
  Promise.resolve(new Response(JSON.stringify(body), { status }))

beforeEach(() => {
  clearTokens()
  vi.restoreAllMocks()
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
