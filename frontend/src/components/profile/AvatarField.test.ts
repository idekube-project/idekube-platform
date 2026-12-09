// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api } from '@/api/client'
import { meQuery } from '@/api/query'
import { toast } from '@/composables/toast'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import AvatarField from './AvatarField.vue'

function mountAvatarField(meData: Record<string, unknown>) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  queryClient.setQueryData(meQuery.queryKey, meData as never)

  const app = createApp({
    render: () => h(AvatarField),
  })
  app.use(VueQueryPlugin, { queryClient })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    cleanup: () => {
      app.unmount()
      host.remove()
      queryClient.clear()
    },
  }
}

describe('AvatarField', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('rejects files larger than 4 MiB client-side without calling the API', async () => {
    const putSpy = vi.spyOn(api, 'PUT')
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const { host, cleanup } = mountAvatarField({
      id: 'u1',
      username: 'alice',
      avatar_url: null,
      permissions: [],
    })
    try {
      const input = host.querySelector<HTMLInputElement>('input[type="file"]')!
      const oversize = new File([new Uint8Array(4 * 1024 * 1024 + 1)], 'huge.png', {
        type: 'image/png',
      })
      Object.defineProperty(input, 'files', { value: [oversize], configurable: true })
      input.dispatchEvent(new Event('change'))
      await nextTick()

      expect(toastError).toHaveBeenCalledWith(en.profile.avatarTooLarge)
      expect(putSpy).not.toHaveBeenCalled()
    } finally {
      cleanup()
    }
  })

  test('disables upload and remove controls while impersonating', () => {
    const { host, cleanup } = mountAvatarField({
      id: 'u1',
      username: 'alice',
      avatar_url: '/v1/users/u1/avatar?v=1',
      permissions: [],
      impersonator: { id: 'admin', username: 'root', until: '2099-01-01T00:00:00Z' },
    })
    try {
      const buttons = [...host.querySelectorAll<HTMLButtonElement>('button')]
      expect(buttons.length).toBe(2)
      expect(buttons.every((b) => b.disabled)).toBe(true)
    } finally {
      cleanup()
    }
  })
})
