// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createApp, defineComponent } from 'vue'
import { afterEach, expect, test, vi } from 'vitest'
import { api } from '@/api/client'
import { useTeamVolumes } from './volumes'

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

test('useTeamVolumes exposes error and recovers via refetch', async () => {
  let fail = true
  vi.spyOn(api, 'GET').mockImplementation((async () => {
    if (fail) {
      return {
        error: { code: 'internal', message: 'db down' },
        response: new Response(null, { status: 500 }),
      }
    }
    return {
      data: {
        items: [{ id: 'vol-1', name: 'Data', team_id: 'team-1', shared: false, shares: [] }],
        total: 1,
      },
      response: new Response(null, { status: 200 }),
    }
  }) as never)

  const { value, unmount } = mountComposable(() => useTeamVolumes(() => 'team-1'))
  try {
    await vi.waitFor(() => expect(value.error.value).toBeTruthy())
    expect(value.volumes.value).toEqual([])

    fail = false
    await value.refetch()
    await vi.waitFor(() => {
      expect(value.error.value).toBeNull()
      expect(value.volumes.value.map((v) => v.id)).toEqual(['vol-1'])
    })
  } finally {
    unmount()
  }
})
