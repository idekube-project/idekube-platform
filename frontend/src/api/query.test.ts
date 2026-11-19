import { QueryClient } from '@tanstack/vue-query'
import { expect, test } from 'vitest'
import { ref } from 'vue'
import { apiQuery, queriesOf } from './query'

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
