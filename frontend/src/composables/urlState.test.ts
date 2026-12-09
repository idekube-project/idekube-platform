// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createMemoryHistory, createRouter, type LocationQueryRaw } from 'vue-router'
import { useFilter, useQueryParam } from './urlState'

describe('urlState', () => {
  test('preserves newer pending patches when an earlier router.replace settles first', async () => {
    const route = reactive({ query: {} as Record<string, string | undefined> })
    const resolvers: Array<() => void> = []
    const seen: LocationQueryRaw[] = []

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/', component: { render: () => h('div') } }],
    })
    await router.push('/')
    await router.isReady()

    // Intercept replace with manually controlled promises to simulate overlapping navigations.
    router.replace = ((to: { query?: LocationQueryRaw }) => {
      const nextQuery = { ...(to.query ?? {}) }
      seen.push(nextQuery)
      return new Promise<void>((resolve) => {
        resolvers.push(() => {
          route.query = nextQuery as Record<string, string | undefined>
          resolve()
        })
      })
    }) as typeof router.replace

    let search!: ReturnType<typeof useFilter>
    let status!: ReturnType<typeof useQueryParam>
    let team!: ReturnType<typeof useQueryParam>

    const host = document.createElement('div')
    const app = createApp({
      setup() {
        search = useFilter('q')
        status = useQueryParam('status')
        team = useQueryParam('team')
        return () => h('div')
      },
    })
    app.use(router)
    app.mount(host)

    try {
      // Patch 1 and Patch 2 overlap before either settles.
      search.value = 'alice'
      status.value = 'running'

      // First replace settles while second is still in flight.
      resolvers[0]!()
      await Promise.resolve()
      await Promise.resolve()

      // Patch 3 arrives before Patch 2 settles: must still include q + status!
      team.value = 'team-1'

      expect(seen[0]).toEqual({ page: undefined, q: 'alice' })
      expect(seen[1]).toEqual({ page: undefined, q: 'alice', status: 'running' })
      expect(seen[2]).toEqual({ page: undefined, q: 'alice', status: 'running', team: 'team-1' })

      resolvers[1]!()
      resolvers[2]!()
      await Promise.resolve()
    } finally {
      app.unmount()
    }
  })
})
