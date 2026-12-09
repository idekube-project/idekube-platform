// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, useRoute } from 'vue-router'
import { api } from './api/client'
import App from './App.vue'
import en from './i18n/en'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('App render error boundary', () => {
  test('catches unexpected child render errors and recovers via Go home', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    vi.spyOn(api, 'GET').mockImplementation((async (path: string) => {
      if (path === '/v1/meta') {
        return {
          data: {
            system: { site_name: 'IDEKube' },
            auth: { captcha: { mode: 'off', provider: 'off', site_key: '' }, providers: [] },
            plugins: [],
            modules: {},
          },
          response: new Response(null, { status: 200 }),
        }
      }
      return {
        data: undefined,
        error: { code: 'unauthenticated', message: 'unauthenticated' },
        response: new Response(null, { status: 401 }),
      }
    }) as never)

    const RouteView = defineComponent({
      setup() {
        const route = useRoute()
        return () => {
          if (route.path === '/crash') throw new Error('boom during render')
          return h('main', 'Safe home')
        }
      },
    })

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', meta: { public: true }, component: RouteView },
        { path: '/crash', name: 'crash', meta: { public: true }, component: RouteView },
        { path: '/login', name: 'login', meta: { public: true }, component: RouteView },
      ],
    })
    await router.push('/crash')
    await router.isReady()

    const host = document.createElement('div')
    document.body.appendChild(host)
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
    const app = createApp(App)
    app.use(VueQueryPlugin, { queryClient })
    app.use(i18n)
    app.use(router)
    app.mount(host)

    try {
      await nextTick()
      await nextTick()

      expect(host.textContent).toContain(en.errorBoundary.title)
      expect(host.textContent).toContain(en.errorBoundary.body)

      const goHomeBtn = [...host.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === en.errorBoundary.goHome,
      )!
      expect(goHomeBtn).toBeDefined()
      goHomeBtn.click()

      await vi.waitFor(() => {
        expect(router.currentRoute.value.path).toBe('/')
        expect(host.textContent).toContain('Safe home')
        expect(host.textContent).not.toContain(en.errorBoundary.title)
      })
    } finally {
      app.unmount()
      host.remove()
    }
  })
})
