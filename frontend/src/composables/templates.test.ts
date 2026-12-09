// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import { api, type Schemas } from '@/api/client'
import { useUsableTemplates } from './templates'

type Template = Schemas['TemplateOut']

const publishedTemplate = (overrides: Partial<Template> = {}): Template =>
  ({
    id: 'tpl-1',
    name: 'Python',
    enabled: true,
    published: {
      number: 1,
      spec: { name: 'Python', description: '', resources: { cpu_m: 1000, memory_mb: 1024 } },
    },
    ...overrides,
  }) as Template

async function flush() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

function mountTemplates(initialId?: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  let handle!: ReturnType<typeof useUsableTemplates>
  const host = document.createElement('div')
  const app = createApp(
    defineComponent({
      setup() {
        handle = useUsableTemplates(true, () => initialId)
        return () => h('div')
      },
    }),
  )
  app.use(VueQueryPlugin, { queryClient })
  app.mount(host)
  return { handle, cleanup: () => app.unmount() }
}

describe('useUsableTemplates', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('exposes fetch error and refetch instead of disguising failures as empty', async () => {
    const getSpy = vi.spyOn(api, 'GET')
    getSpy.mockResolvedValueOnce({
      error: { code: 'internal_error', message: 'db down' },
      response: new Response(null, { status: 500 }),
    } as never)

    const { handle, cleanup } = mountTemplates()
    try {
      await flush()
      expect(handle.error.value).toBeTruthy()
      expect(handle.options.value).toEqual([])
      expect(handle.requestedUnavailable.value).toBe(false)

      getSpy.mockResolvedValueOnce({
        data: { items: [publishedTemplate()], total: 1 },
        response: new Response(null, { status: 200 }),
      } as never)
      await handle.refetch()
      await flush()
      expect(handle.error.value).toBeNull()
      expect(handle.options.value.map((t) => t.id)).toEqual(['tpl-1'])
    } finally {
      cleanup()
    }
  })

  test('flags unavailable or disabled deep-linked template IDs', async () => {
    const getSpy = vi.spyOn(api, 'GET')
    getSpy.mockImplementation(((path: string) => {
      if (path === '/v1/templates') {
        return Promise.resolve({
          data: { items: [publishedTemplate({ id: 'tpl-1' })], total: 1 },
          response: new Response(null, { status: 200 }),
        })
      }
      return Promise.resolve({
        data: publishedTemplate({ id: 'tpl-disabled', enabled: false }),
        response: new Response(null, { status: 200 }),
      })
    }) as never)

    const { handle, cleanup } = mountTemplates('tpl-disabled')
    try {
      await flush()
      expect(handle.ready.value).toBe(true)
      expect(handle.requestedUnavailable.value).toBe(true)
      expect(handle.preferred.value?.id).toBe('tpl-1')
    } finally {
      cleanup()
    }
  })
})
