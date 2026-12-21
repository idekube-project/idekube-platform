// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createApp, defineComponent } from 'vue'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { resetSessionState } from '@/api/auth'
import { api } from '@/api/client'
import {
  resetTeamSelection,
  useTeam,
  useTeamRoles,
  useTeamSearch,
  useWorkspaceAccess,
} from './team'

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

beforeEach(() => {
  localStorage.clear()
  resetTeamSelection()
})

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

test('resetSessionState resets team selection back to the personal default', async () => {
  mockGet((path) => {
    if (path === '/v1/users/me') return { id: 'user-1', permissions: [] }
    if (path === '/v1/teams') {
      return {
        items: [
          { id: 'personal-1', name: 'Personal', personal: true, members: 1, my_role: 'owner' },
          { id: 'shared-1', name: 'Shared', personal: false, members: 3, my_role: 'member' },
        ],
        total: 2,
      }
    }
    throw new Error(`unexpected GET ${path}`)
  })

  const { value: team, unmount } = mountComposable(() => useTeam())
  await vi.waitFor(() => expect(team.current.value?.id).toBe('personal-1'))

  team.select('shared-1')
  await vi.waitFor(() => {
    expect(team.current.value?.id).toBe('shared-1')
    expect(localStorage.getItem('idekube.team')).toBe('shared-1')
  })

  resetSessionState()
  await vi.waitFor(() => {
    expect(team.current.value?.id).toBe('personal-1')
    expect(localStorage.getItem('idekube.team')).toBeNull()
  })
  unmount()
})

test('clears stale persisted team selection when team detail returns 404', async () => {
  vi.spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/v1/users/me') {
      return {
        data: { id: 'user-2', permissions: [] },
        response: new Response(null, { status: 200 }),
      }
    }
    if (path === '/v1/teams') {
      return {
        data: {
          items: [
            { id: 'personal-2', name: 'User 2', personal: true, members: 1, my_role: 'owner' },
          ],
          total: 1,
        },
        response: new Response(null, { status: 200 }),
      }
    }
    if (path === '/v1/teams/{team_id}') {
      return {
        error: { code: 'not_found', message: 'team not found' },
        response: new Response(null, { status: 404 }),
      }
    }
    throw new Error(`unexpected GET ${path}`)
  }) as never)

  const { value: team, unmount } = mountComposable(() => useTeam())
  team.select('stale-other-user-team')

  await vi.waitFor(() => {
    expect(localStorage.getItem('idekube.team')).toBeNull()
    expect(team.current.value?.id).toBe('personal-2')
  })
  unmount()
})

test('useTeamSearch exposes error and recovers via refetch', async () => {
  let fail = true
  vi.spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/v1/teams') {
      if (fail) {
        return {
          error: { code: 'internal', message: 'temporarily unavailable' },
          response: new Response(null, { status: 500 }),
        }
      }
      return {
        data: {
          items: [{ id: 'team-1', name: 'Alpha', personal: false, members: 2, my_role: 'member' }],
          total: 1,
        },
        response: new Response(null, { status: 200 }),
      }
    }
    throw new Error(`unexpected GET ${path}`)
  }) as never)

  const { value, unmount } = mountComposable(() => useTeamSearch())
  try {
    await vi.waitFor(() => expect(value.error.value).toBeTruthy())
    expect(value.items.value).toEqual([])

    fail = false
    await value.refetch()
    await vi.waitFor(() => {
      expect(value.error.value).toBeNull()
      expect(value.items.value.map((t) => t.id)).toEqual(['team-1'])
    })
  } finally {
    unmount()
  }
})

test('a member cannot open or operate a workspace whose creator is gone', async () => {
  mockGet((path) =>
    path === '/v1/users/me'
      ? { id: 'member', permissions: [] }
      : { items: [{ id: 'team', my_role: 'member' }], total: 1 },
  )
  const { value: access, unmount } = mountComposable(() => useWorkspaceAccess())
  try {
    await vi.waitFor(() =>
      expect(access.canAccess({ team_id: 'team', created_by: 'member' })).toBe(true),
    )
    expect(access.canAccess({ team_id: 'team', created_by: null })).toBe(false)
    expect(access.canMaintain({ team_id: 'team', created_by: null })).toBe(false)
  } finally {
    unmount()
  }
})
