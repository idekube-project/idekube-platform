// @vitest-environment jsdom
import { QueryClient } from '@tanstack/vue-query'
import { afterEach, expect, test, vi } from 'vitest'
import { ref } from 'vue'
import { apiInfiniteQuery, apiQuery, queriesOf } from './query'

afterEach(() => vi.restoreAllMocks())

// Two queries share a key only when they ask the same thing, whatever the
// page that makes them.
test('a query is keyed by its endpoint and what it asks', async () => {
  const team = ref('a')
  const query = apiQuery('/v1/volumes', () => ({ params: { query: { team_id: team.value } } }))
  const client = new QueryClient()
  const fetched = () =>
    client.ensureQueryData({ ...query, queryFn: () => ({ items: [], total: 0 }) })
  await fetched()
  team.value = 'b'
  await fetched()
  const hashes = client
    .getQueryCache()
    .getAll()
    .map(({ queryHash }) => queryHash)
  expect(hashes).toEqual([
    '["/v1/volumes",{"params":{"query":{"team_id":"a"}}}]',
    '["/v1/volumes",{"params":{"query":{"team_id":"b"}}}]',
  ])
})

// What an action changes is named by resource: its every endpoint, and no
// other resource's.
test('a resource names the queries of its endpoints', () => {
  const { predicate } = queriesOf('workspaces', 'sidecar')
  const of = (...queryKey: unknown[]) => predicate({ queryKey })
  expect(of('/v1/workspaces')).toBe(true)
  expect(of('/v1/workspaces/{workspace_id}/variables', {})).toBe(true)
  expect(of('sidecar', 'files', 'abc', '')).toBe(true)
  expect(of('/v1/workers')).toBe(false)
  expect(of('/v1/users/me')).toBe(false)
})

test('cancelling an apiQuery aborts the underlying fetch signal', async () => {
  let receivedSignal: AbortSignal | undefined
  vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
    receivedSignal = init?.signal ?? (input instanceof Request ? input.signal : undefined)
    return new Promise((_, reject) => {
      receivedSignal?.addEventListener('abort', () =>
        reject(new DOMException('Aborted', 'AbortError')),
      )
    })
  })

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const query = apiQuery('/v1/users', () => ({
    baseUrl: 'http://localhost',
    params: { query: { q: 'ada' } },
  }))
  const pending = client.fetchQuery(query)
  await vi.waitFor(() => expect(receivedSignal).toBeDefined())
  expect(receivedSignal?.aborted).toBe(false)

  await client.cancelQueries({ queryKey: query.queryKey })
  expect(receivedSignal?.aborted).toBe(true)
  await expect(pending).rejects.toThrow()
})

test('apiInfiniteQuery keys by resource and advances offsets until total is reached', () => {
  const query = apiInfiniteQuery('/v1/teams', () => ({ params: { query: { q: 'lab' } } }), 50)
  const { predicate } = queriesOf('teams')
  expect(predicate({ queryKey: query.queryKey })).toBe(true)
  expect(
    query.getNextPageParam(
      { items: Array(50).fill({}), total: 120 } as never,
      [{ items: Array(50).fill({}), total: 120 }] as never,
    ),
  ).toBe(50)
  expect(
    query.getNextPageParam(
      { items: Array(20).fill({}), total: 70 } as never,
      [
        { items: Array(50).fill({}), total: 70 },
        { items: Array(20).fill({}), total: 70 },
      ] as never,
    ),
  ).toBeUndefined()
  // An empty page stops pagination even if total still exceeds loaded (e.g. concurrent deletions).
  expect(
    query.getNextPageParam(
      { items: [], total: 70 } as never,
      [
        { items: Array(50).fill({}), total: 70 },
        { items: [], total: 70 },
      ] as never,
    ),
  ).toBeUndefined()
})
