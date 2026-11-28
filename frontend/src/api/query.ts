import { QueryClient, queryOptions } from '@tanstack/vue-query'
import type { ClientPathsWithMethod, MaybeOptionalInit } from 'openapi-fetch'
import { type MaybeRefOrGetter, computed, toValue } from 'vue'
import { ApiError, api, unwrap } from './client'
import type { paths } from './schema'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      // What may pass is asked again, e.g. while replicas roll over; a
      // refusal is not.
      retry: (count, error) => (!(error instanceof ApiError) || error.passing) && count < 3,
      retryDelay: (count, error) =>
        error instanceof ApiError && error.retryAfter
          ? error.retryAfter * 1000
          : Math.min(1000 * 2 ** count, 10_000),
    },
  },
})

type Gets = ClientPathsWithMethod<typeof api, 'get'>

/** What a GET of path answers with. */
type Answer<P extends Gets> = paths[P] extends {
  get: { responses: { 200: { content: { 'application/json': infer T } } } }
}
  ? T
  : unknown

type PagedGets = {
  [P in Gets]: Answer<P> extends { items: readonly unknown[]; total: number } ? P : never
}[Gets]

type PagedAnswer<P extends PagedGets> =
  Answer<P> extends { items: readonly unknown[]; total: number } ? Answer<P> : never

/**
 * A query of one endpoint, keyed by the endpoint and what it is asked with:
 * two queries share a key only when they ask the same thing.
 */
export function apiQuery<P extends Gets>(
  path: P,
  init?: MaybeRefOrGetter<MaybeOptionalInit<paths[P], 'get'>>,
) {
  return queryOptions({
    queryKey: [path, init] as const,
    queryFn: ({ signal }) =>
      unwrap(api.GET(path, ...([{ ...toValue(init), signal }] as never[]))) as Promise<Answer<P>>,
  })
}

/**
 * A paginated query of one list endpoint, keyed by the endpoint and its filter
 * parameters, fetching pages of `pageSize` on demand.
 */
export function apiInfiniteQuery<P extends PagedGets>(
  path: P,
  init?: MaybeRefOrGetter<MaybeOptionalInit<paths[P], 'get'>>,
  pageSize = 50,
) {
  const paramsKey = computed<unknown>(() => toValue(init) ?? null)
  return {
    queryKey: [path as string, 'pages', paramsKey, pageSize] as const,
    initialPageParam: 0,
    queryFn: ({
      pageParam,
      signal,
    }: {
      pageParam: number
      signal: AbortSignal
    }): Promise<PagedAnswer<P>> => {
      const base = (toValue(init) ?? {}) as { params?: { query?: Record<string, unknown> } }
      return unwrap(
        api.GET(
          path,
          ...([
            {
              ...base,
              params: {
                ...base.params,
                query: {
                  ...base.params?.query,
                  limit: pageSize,
                  offset: pageParam,
                },
              },
              signal,
            },
          ] as never[]),
        ),
      ) as Promise<PagedAnswer<P>>
    },
    getNextPageParam: (lastPage: PagedAnswer<P>, allPages: PagedAnswer<P>[]) => {
      if (lastPage.items.length === 0) return undefined
      const loaded = allPages.reduce((sum, page) => sum + page.items.length, 0)
      return loaded < lastPage.total ? loaded : undefined
    },
  }
}

type ResourceOf<P> = P extends `/v1/${infer R}/${string}`
  ? R
  : P extends `/v1/${infer R}`
    ? R
    : never

/**
 * A resource of the API, the first segment of its paths, e.g. workspaces;
 * or sidecar, what workspaces' sidecars serve.
 */
export type Resource = ResourceOf<Gets> | 'sidecar'

const resourceOf = (key: unknown) =>
  typeof key === 'string' && key.startsWith('/v1/') ? key.split('/')[2] : key

/** The queries of resources, e.g. to invalidate after changing them. */
export const queriesOf = (...resources: Resource[]) => ({
  predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
    resources.includes(resourceOf(queryKey[0]) as Resource),
})

export const meQuery = queryOptions({ ...apiQuery('/v1/users/me'), staleTime: 60_000 })
export const rolesQuery = queryOptions({ ...apiQuery('/v1/roles'), staleTime: 60_000 })
export const metaQuery = queryOptions({ ...apiQuery('/v1/meta'), staleTime: 60_000 })

// The workers new workspaces and volumes may go to; choosing one only
// matters once there are several.
export const locationsQuery = queryOptions({
  ...apiQuery('/v1/workers/locations'),
  staleTime: 60_000,
})

/** The problems of a template's source, as the editor shows them. */
export const templateCheck = (source: MaybeRefOrGetter<string>) =>
  queryOptions({
    queryKey: ['template-language', 'check', source] as const,
    queryFn: ({ signal }) =>
      unwrap(
        api.POST('/v1/template-language/check', { body: { source: toValue(source) }, signal }),
      ),
    staleTime: Infinity,
  })
