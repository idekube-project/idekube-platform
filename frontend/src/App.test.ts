// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, useRoute } from 'vue-router'
import { clearTokens, signedIn } from './api/auth'
import { api } from './api/client'
import { meQuery } from './api/query'
import App from './App.vue'
import { locale } from './i18n'
import en from './i18n/en'

afterEach(() => {
  clearTokens()
  locale.value = 'en'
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

describe('App locale sync', () => {
  const sampleMe = (loc: string) => ({
    id: 'user-1',
    username: 'ada',
    name: 'Ada',
    email: null,
    locale: loc,
    role: 'admin',
    permissions: [],
    mfa_enabled: false,
    has_password: true,
    personal_team_id: 'team-1',
  })

  function mockMetaAndMe(loc: string) {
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
      if (path === '/v1/users/me') {
        return {
          data: sampleMe(loc),
          response: new Response(null, { status: 200 }),
        }
      }
      return {
        data: undefined,
        error: { code: 'not_found', message: 'not found' },
        response: new Response(null, { status: 404 }),
      }
    }) as never)
  }

  async function mountApp() {
    if (!window.matchMedia) {
      Object.defineProperty(window, 'matchMedia', {
        writable: true,
        value: () => ({
          matches: false,
          media: '',
          addEventListener: () => {},
          removeEventListener: () => {},
        }),
      })
    }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        {
          path: '/',
          name: 'home',
          meta: { public: true },
          component: { template: '<main>Home</main>' },
        },
        {
          path: '/login',
          name: 'login',
          meta: { public: true },
          component: { template: '<main>Login</main>' },
        },
      ],
    })
    await router.push('/')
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
    return { app, host, queryClient }
  }

  test('ignores navigation-aborted locale sync failures without console errors', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    mockMetaAndMe('zh')
    const patchSpy = vi
      .spyOn(api, 'PATCH')
      .mockRejectedValue(new TypeError('Failed to fetch') as never)

    locale.value = 'en'
    signedIn.value = true
    const { app, host } = await mountApp()
    try {
      await vi.waitFor(() => {
        expect(patchSpy).toHaveBeenCalledWith(
          '/v1/users/me',
          expect.objectContaining({
            body: { locale: 'en' },
            signal: expect.any(AbortSignal),
          }),
        )
      })
      await nextTick()
      await nextTick()
      expect(consoleError).not.toHaveBeenCalled()
      expect(host.textContent).not.toContain(en.errorBoundary.title)
    } finally {
      app.unmount()
      host.remove()
    }
  })

  test('aborts in-flight locale sync on sign-out and ignores stale responses', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    mockMetaAndMe('zh')
    let capturedSignal: AbortSignal | undefined
    let resolvePatch!: (value: unknown) => void
    const patchSpy = vi.spyOn(api, 'PATCH').mockImplementation(((
      _path: string,
      opts?: { signal?: AbortSignal },
    ) => {
      capturedSignal = opts?.signal
      return new Promise((resolve) => {
        resolvePatch = resolve
      })
    }) as never)

    locale.value = 'en'
    signedIn.value = true
    const { app, host, queryClient } = await mountApp()
    try {
      await vi.waitFor(() => {
        expect(patchSpy).toHaveBeenCalledTimes(1)
      })
      expect(capturedSignal?.aborted).toBe(false)

      clearTokens()
      await nextTick()
      expect(capturedSignal?.aborted).toBe(true)

      resolvePatch({
        data: sampleMe('en'),
        response: new Response(null, { status: 200 }),
      })
      await nextTick()
      await nextTick()
      expect(queryClient.getQueryData(meQuery.queryKey)).toBeUndefined()
      expect(consoleError).not.toHaveBeenCalled()
    } finally {
      app.unmount()
      host.remove()
    }
  })
})
