// @vitest-environment jsdom
import { afterEach, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { theme } from '@/composables/theme'
import en from '@/i18n/en'
import Turnstile from './Turnstile.vue'

function mountTurnstile(onFailed?: () => void) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const token = ref('')
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(Turnstile, {
        modelValue: token.value,
        'onUpdate:modelValue': (v: string) => (token.value = v),
        siteKey: 'site-key',
        action: 'login',
        onFailed,
      }),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    token,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

afterEach(() => {
  delete window.turnstile
  theme.value = 'system'
  vi.restoreAllMocks()
})

describe('Turnstile', () => {
  test('renders visible error + Retry UI on challenge failure and recovers on Retry', async () => {
    let errorCb: (() => void) | undefined
    let successCb: ((token: string) => void) | undefined
    const renderMock = vi.fn((_el: HTMLElement, opts: Record<string, unknown>) => {
      errorCb = opts['error-callback'] as () => void
      successCb = opts.callback as (token: string) => void
      return 'widget-1'
    })
    window.turnstile = { render: renderMock, remove: vi.fn(), reset: vi.fn() }

    const onFailed = vi.fn()
    const { host, token, cleanup } = mountTurnstile(onFailed)

    try {
      await vi.waitFor(() => expect(renderMock).toHaveBeenCalledTimes(1))

      const staleSuccess = successCb
      errorCb?.()
      staleSuccess?.('stale')
      await nextTick()
      expect(token.value).toBe('')
      expect(window.turnstile.remove).toHaveBeenCalledExactlyOnceWith('widget-1')

      expect(onFailed).toHaveBeenCalledTimes(1)
      const alert = host.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain(en.common.challengeFailed)

      const retryBtn = [...alert!.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.common.retry),
      )!
      retryBtn.click()
      await vi.waitFor(() => expect(renderMock).toHaveBeenCalledTimes(2))
      expect(host.querySelector('[role="alert"]')).toBeNull()

      successCb?.('solved-token')
      await nextTick()
      expect(token.value).toBe('solved-token')
    } finally {
      cleanup()
    }
  })

  test('removes a widget that fails during render and ignores later callbacks', async () => {
    const remove = vi.fn()
    window.turnstile = {
      render: (_el, options) => {
        const fail = options['error-callback'] as () => void
        fail()
        return 'failed'
      },
      remove,
      reset: vi.fn(),
    }
    const { host, cleanup } = mountTurnstile()
    try {
      await vi.waitFor(() => expect(host.querySelector('[role="alert"]')).not.toBeNull())
    } finally {
      cleanup()
    }
    expect(remove).toHaveBeenCalledExactlyOnceWith('failed')
  })

  test('re-renders widget when theme changes between light and dark', async () => {
    const renderMock = vi.fn<(el: HTMLElement, opts: Record<string, unknown>) => string>(
      () => 'widget-1',
    )
    const removeMock = vi.fn()
    window.turnstile = { render: renderMock, remove: removeMock, reset: vi.fn() }
    theme.value = 'light'

    const { cleanup } = mountTurnstile()

    try {
      await vi.waitFor(() => expect(renderMock).toHaveBeenCalledTimes(1))
      expect(renderMock.mock.calls[0]?.[1]).toMatchObject({ theme: 'light' })

      theme.value = 'dark'
      await vi.waitFor(() => expect(renderMock).toHaveBeenCalledTimes(2))
      expect(removeMock).toHaveBeenCalledWith('widget-1')
      expect(renderMock.mock.calls[1]?.[1]).toMatchObject({ theme: 'dark' })
    } finally {
      cleanup()
    }
  })
})
