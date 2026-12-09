// @vitest-environment jsdom
import { describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { ApiError } from '@/api/client'
import en from '@/i18n/en'
import FormPage from './FormPage.vue'

async function mountFormPage(props: { error?: unknown; retry?: () => void; loading?: boolean }) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const loading = ref(props.loading ?? false)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const BlankView = () => h('div')
  const EditView = defineComponent({
    setup() {
      return () =>
        h(
          FormPage,
          {
            title: 'Edit thing',
            back: '/',
            backLabel: 'Back',
            action: 'Save',
            ready: true,
            dirty: false,
            loading: loading.value,
            error: props.error,
            retry: props.retry,
          },
          { default: () => h('div', 'Fields') },
        )
    },
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: BlankView },
      { path: '/edit', component: EditView },
    ],
  })
  await router.push('/edit')
  await router.isReady()

  const app = createApp(RouterView)
  app.use(i18n)
  app.use(router)
  app.mount(host)
  await nextTick()

  return {
    host,
    loading,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('FormPage', () => {
  test('renders Retry button on load-error State when retry prop is provided', async () => {
    const retry = vi.fn()
    const { host, cleanup } = await mountFormPage({
      error: new ApiError('internal', 'failed', 500),
      retry,
    })
    try {
      const retryBtn = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.common.retry),
      )!
      expect(retryBtn).toBeDefined()
      retryBtn.click()
      expect(retry).toHaveBeenCalledTimes(1)
    } finally {
      cleanup()
    }
  })

  test('disables Cancel button while loading and restores link once finished', async () => {
    const { host, loading, cleanup } = await mountFormPage({ loading: true })
    try {
      const cancelBtn = [...host.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === en.common.cancel,
      )!
      expect(cancelBtn).toBeDefined()
      expect(cancelBtn.disabled).toBe(true)

      loading.value = false
      await nextTick()
      const cancelLink = [...host.querySelectorAll<HTMLAnchorElement>('a')].find(
        (a) => a.textContent?.trim() === en.common.cancel,
      )
      expect(cancelLink).toBeDefined()
      expect(cancelLink!.getAttribute('href')).toBe('/')
    } finally {
      cleanup()
    }
  })
})
