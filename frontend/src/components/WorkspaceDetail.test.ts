// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, expect, test, vi } from 'vitest'
import { createApp, h } from 'vue'
import { api } from '@/api/client'
import { call } from '@/api/sidecar'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import { diagnosticText } from '@/i18n/errors'
import WorkspaceDetail from './WorkspaceDetail.vue'

vi.mock('@/components/ModuleSlot.vue', () => ({ default: () => null }))
vi.mock('@/components/common/Modal.vue', () => ({
  default: {
    render(this: { $slots: { default: () => unknown } }) {
      return this.$slots.default()
    },
  },
}))

beforeAll(() => loadLocale('en'))
afterEach(() => {
  vi.restoreAllMocks()
})

test('shows operator diagnostics, distinguishes a failed or partial mount list from an empty one and retries', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  const host = document.createElement('div')
  const now = new Date().toISOString()
  client.setQueryData(
    ['/v1/workspaces/{workspace_id}', { params: { path: { workspace_id: 'ws' } } }],
    {
      id: 'ws',
      name: 'Lab',
      team_id: 'team',
      desired: 'running',
      phase: 'failed',
      endpoints: [],
      cpu_m: 500,
      memory_mb: 1024,
      last_active_at: now,
      started_at: now,
      created_at: now,
      worker: { name: 'worker-a', online: true },
      status_message: 'the driver timed out',
      status_code: 'timeout',
      startup_diagnostic: 'workspace CrashLoopBackOff exit=1',
      mount_count: 2,
    },
  )
  client.setQueryData(['/v1/users/me', undefined], {
    id: 'ops',
    permissions: ['workspace:read', 'storage:read'],
  })
  client.setQueryData(['/v1/teams', { params: { query: { limit: 100 } } }], { items: [], total: 0 })
  let fail = true
  vi.spyOn(api, 'GET').mockImplementation((async (path: string, init: unknown) => {
    if (path === '/v1/volumes') {
      expect(init).toMatchObject({ params: { query: { workspace_id: 'ws', all: true } } })
      if (fail)
        return {
          error: { code: 'forbidden', message: 'missing scope' },
          response: new Response(null, { status: 403, headers: { 'X-Request-ID': 'trace-1' } }),
        }
      return {
        data: {
          items: [
            {
              id: 'vol',
              name: 'data',
              phase: 'lost',
              size_mb: 512,
              status_message: 'claim lost',
              mounts: [
                { workspace_id: 'ws', mount_path: '/data', read_only: true },
                { workspace_id: 'other', mount_path: '/other', read_only: false },
              ],
            },
          ],
          total: 1,
        },
        response: new Response(),
      }
    }
    return { data: [], response: new Response() }
  }) as never)
  const app = createApp({ render: () => h(WorkspaceDetail, { id: 'ws' }) })
  app.use(VueQueryPlugin, { queryClient: client })
  app.use(i18n)
  app.mount(host)
  try {
    await vi.waitFor(() => expect(host.textContent).toContain('missing scope'))
    for (const fact of [
      'HTTP 403',
      'trace-1',
      'timeout',
      'the driver timed out',
      'CrashLoopBackOff exit=1',
      'worker-a',
    ])
      expect(host.textContent).toContain(fact)
    expect(host.textContent).not.toContain(en.workspace.uptime)
    expect(host.textContent).toContain(en.workspace.lastStarted)
    expect(host.textContent).not.toContain(en.volume.noneAttached)
    fail = false
    host.querySelector<HTMLButtonElement>('[role=alert] button')!.click()
    await vi.waitFor(() => expect(host.textContent).toContain('/data'))
    expect(host.textContent).not.toContain('/other')
    expect(host.textContent).toContain('claim lost')
    expect(host.textContent).toContain('1 of 2')
    expect(host.textContent).not.toContain(en.volume.noneAttached)
  } finally {
    app.unmount()
    client.clear()
  }
})

test('retains the parsed sidecar problem when openapi-fetch consumed the response body', async () => {
  const response = Response.json({ detail: 'the volume is mounted read-only' }, { status: 403 })
  const error: unknown = await response.json()
  const failure: unknown = await call(Promise.resolve({ response, error })).catch(
    (err: unknown) => err,
  )
  expect(diagnosticText(failure)).toContain('the volume is mounted read-only')
  expect(diagnosticText(failure)).toContain('HTTP 403')
})
