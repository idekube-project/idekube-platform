// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import * as auth from '@/api/auth'
import { meQuery } from '@/api/query'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import ImpersonationBanner from './ImpersonationBanner.vue'

describe('ImpersonationBanner', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('disables the stop button with loading state while logout is in flight', async () => {
    let finishLogout!: () => void
    const logoutSpy = vi.spyOn(auth, 'logout').mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          finishLogout = resolve
        }),
    )

    const host = document.createElement('div')
    document.body.appendChild(host)
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    })
    queryClient.setQueryData(meQuery.queryKey, {
      id: 'u1',
      username: 'alice',
      permissions: [],
      impersonator: { id: 'admin', username: 'root', until: '2099-01-01T00:00:00Z' },
    } as never)

    const app = createApp({ render: () => h(ImpersonationBanner) })
    app.use(VueQueryPlugin, { queryClient })
    app.use(i18n)
    app.mount(host)

    try {
      const btn = host.querySelector<HTMLButtonElement>('button')!
      expect(btn.textContent?.trim()).toBe(en.impersonation.stop)
      expect(btn.disabled).toBe(false)

      btn.click()
      await nextTick()
      expect(logoutSpy).toHaveBeenCalledTimes(1)
      expect(btn.disabled).toBe(true)

      finishLogout()
      await Promise.resolve()
      await nextTick()
      expect(btn.disabled).toBe(false)
    } finally {
      app.unmount()
      host.remove()
      queryClient.clear()
    }
  })
})
