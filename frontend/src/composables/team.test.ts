// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createApp, defineComponent } from 'vue'
import { afterEach, expect, test, vi } from 'vitest'
import { api } from '@/api/client'
import { useTeamRoles, useWorkspaceAccess } from './team'

function mockGet(handler: (path: string, init?: unknown) => unknown) {
  return vi.spyOn(api, 'GET').mockImplementation((async (path: string, init?: unknown) => ({
    data: handler(path, init),
    response: new Response(null, { status: 200 }),
  })) as never)
}

function mountComposable<T>(setup: () => T) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let value!: T
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(
    defineComponent({
      setup() {
        value = setup()
        return () => null
      },
    }),
  )
  app.use(VueQueryPlugin, { queryClient })
  app.mount(root)
  return {
    value,
    unmount: () => {
      app.unmount()
      root.remove()
    },
  }
}

afterEach(() => {
  vi.restoreAllMocks()
})

test('resolves team roles on demand when the caller has more teams than the initial page', async () => {
  const getMock = mockGet((path, init) => {
    if (path === '/v1/users/me') {
      return { id: 'user-1', permissions: [] }
    }
    if (path === '/v1/teams') {
      return {
        items: [{ id: 'team-1', name: 'First', personal: true, members: 1, my_role: 'owner' }],
        total: 600,
      }
    }
    if (path === '/v1/teams/{team_id}') {
      const id = (init as { params?: { path?: { team_id?: string } } })?.params?.path?.team_id
      return { id, name: 'Team 550', personal: false, members: 5, my_role: 'admin' }
    }
    throw new Error(`unexpected GET ${path}`)
  })

  const { value: access, unmount } = mountComposable(() => useWorkspaceAccess())

  await vi.waitFor(() => {
    expect(access.canAccess({ team_id: 'team-1', created_by: 'other' })).toBe(true)
  })

  // Team #550 is absent from page 1, so first lookup triggers an on-demand fetch
  // and reactively flips to true once GET /v1/teams/team-550 resolves.
  expect(access.canAccess({ team_id: 'team-550', created_by: 'other' })).toBe(false)
  await vi.waitFor(() => {
    expect(access.canAccess({ team_id: 'team-550', created_by: 'other' })).toBe(true)
  })
  expect(getMock).toHaveBeenCalledWith(
    '/v1/teams/{team_id}',
    expect.objectContaining({ params: { path: { team_id: 'team-550' } } }),
  )
  unmount()
})

test('does not fetch team details on demand when the initial teams page is not truncated', async () => {
  const getMock = mockGet((path) => {
    if (path === '/v1/teams') {
      return {
        items: [{ id: 'team-1', name: 'Only', personal: true, members: 1, my_role: 'owner' }],
        total: 1,
      }
    }
    throw new Error(`unexpected GET ${path}`)
  })

  const { value: roles, unmount } = mountComposable(() => useTeamRoles())

  await vi.waitFor(() => expect(roles.roleOf('team-1')).toBe('owner'))
  expect(roles.roleOf('unknown-team')).toBeUndefined()
  await Promise.resolve()
  expect(getMock).not.toHaveBeenCalledWith('/v1/teams/{team_id}', expect.anything())
  unmount()
})
