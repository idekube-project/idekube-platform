// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { ApiError } from '@/api/client'
import type { UsableTemplatesHandle } from '@/composables/templates'
import { i18n, loadLocale } from '@/i18n'
import TemplatePicker from './TemplatePicker.vue'

function makePicker(overrides: Partial<Record<keyof UsableTemplatesHandle, unknown>> = {}) {
  const search = ref('')
  const refetch = vi.fn()
  return {
    picker: {
      search,
      setSearch: (v: string) => {
        search.value = v
      },
      options: ref([]),
      ready: ref(true),
      error: ref<unknown>(null),
      refetch,
      requestedUnavailable: ref(false),
      preferred: ref(undefined),
      byId: () => undefined,
      total: ref(0),
      hasMore: ref(false),
      loading: ref(false),
      loadingMore: ref(false),
      loadMore: vi.fn(),
      ...overrides,
    } as unknown as UsableTemplatesHandle,
    refetch,
  }
}

async function mountPicker(
  picker: UsableTemplatesHandle,
  permissions: string[] = ['template:author'],
) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(['/v1/users/me', undefined], {
    id: 'u1',
    username: 'alice',
    permissions,
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: { render: () => h('div') } },
      { path: '/templates', name: 'templates', component: { render: () => h('div') } },
      { path: '/templates/new', name: 'template-new', component: { render: () => h('div') } },
    ],
  })
  await router.push('/')
  await router.isReady()

  const selected = ref('')
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () =>
      h(TemplatePicker, {
        modelValue: selected.value,
        'onUpdate:modelValue': (v: string) => (selected.value = v),
        picker,
      }),
  })
  app.use(i18n)
  app.use(VueQueryPlugin, { queryClient })
  app.use(router)
  app.mount(host)
  await nextTick()
  return {
    host,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('TemplatePicker', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('renders explicit prerequisite alert with create-template CTA when 0 templates exist', async () => {
    const { picker } = makePicker()
    const { host, cleanup } = await mountPicker(picker, ['template:author'])
    try {
      const alert = host.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain('No templates available')
      const createLink = host.querySelector('a[href="/templates/new"]')
      expect(createLink).not.toBeNull()
      const listLink = host.querySelector('a[href="/templates"]')
      expect(listLink).not.toBeNull()
    } finally {
      cleanup()
    }
  })

  test('renders error alert with retry button instead of empty state when fetch fails', async () => {
    const { picker, refetch } = makePicker({
      error: ref(new ApiError('internal_error', 'boom', 500)),
    })
    const { host, cleanup } = await mountPicker(picker)
    try {
      const alert = host.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).not.toContain('No templates available')
      const retryBtn = host.querySelector('button')
      expect(retryBtn).not.toBeNull()
      retryBtn!.click()
      expect(refetch).toHaveBeenCalledTimes(1)
    } finally {
      cleanup()
    }
  })

  test('shows unavailable notice for missing deep-linked template', async () => {
    const { picker } = makePicker({ requestedUnavailable: ref(true) })
    const { host, cleanup } = await mountPicker(picker)
    try {
      const status = host.querySelector('[role="status"]')
      expect(status).not.toBeNull()
      expect(status!.textContent).toContain('requested template is unavailable')
    } finally {
      cleanup()
    }
  })
})
