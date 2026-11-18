import { QueryClient, queryOptions } from '@tanstack/vue-query'
import { ApiError, api, unwrap } from './client'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: (count, error) => !(error instanceof ApiError) && count < 2,
    },
  },
})

export const meQuery = queryOptions({
  queryKey: ['me'],
  queryFn: () => unwrap(api.GET('/v1/users/me')),
  staleTime: 60_000,
})

export const rolesQuery = queryOptions({
  queryKey: ['roles'],
  queryFn: () => unwrap(api.GET('/v1/roles')),
  staleTime: 60_000,
})

export const metaQuery = queryOptions({
  queryKey: ['meta'],
  queryFn: () => unwrap(api.GET('/v1/meta')),
  staleTime: 60_000,
})

// The workers new workspaces and volumes may go to; choosing one only
// matters once there are several.
export const locationsQuery = queryOptions({
  queryKey: ['workers', 'locations'],
  queryFn: () => unwrap(api.GET('/v1/workers/locations')),
  staleTime: 60_000,
})
