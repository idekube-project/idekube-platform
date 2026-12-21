// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h } from 'vue'
import { api, type Schemas } from '@/api/client'
import { i18n, loadLocale } from '@/i18n'
import * as confirmMod from './confirm'
import { toast } from './toast'
import { requestedPath, stopReasonText, useWorkspaceActions } from './workspaceActions'

type Workspace = Schemas['WorkspaceOut']

const sampleWorkspace = (overrides: Partial<Workspace> = {}): Workspace =>
  ({
    id: 'ws-1',
    name: 'dev-box',
    phase: 'running',
    desired: 'running',
    status_code: '',
    status_message: '',
    stop_reason: '',
    managed: null,
    ...overrides,
  }) as Workspace

function mountActions() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  let actions!: ReturnType<typeof useWorkspaceActions>
  const host = document.createElement('div')
  const app = createApp(
    defineComponent({
      setup() {
        actions = useWorkspaceActions()
        return () => h('div')
      },
    }),
  )
  app.use(i18n)
  app.use(VueQueryPlugin, { queryClient })
  app.mount(host)
  return { actions, cleanup: () => app.unmount() }
}

describe('workspaceActions helpers', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('requestedPath preserves relative paths and rejects unsafe targets', () => {
    expect(requestedPath('/lab/tree/a.py?kernel=py')).toBe('/lab/tree/a.py?kernel=py')
    expect(requestedPath('https://ws.example.com/app?x=1')).toBe('/app?x=1')
    expect(requestedPath('')).toBe('/')
    expect(requestedPath(undefined)).toBe('/')
    expect(requestedPath('//evil.example/phish')).toBe('/')
    expect(requestedPath('javascript:alert(1)')).toBe('/')
    expect(requestedPath('/bad\\path')).toBe('/')
    expect(requestedPath('/bad\npath')).toBe('/')
  })

  test('stopReasonText localizes known reasons and formats custom module reasons', () => {
    expect(stopReasonText('')).toBe('')
    expect(stopReasonText(undefined)).toBe('')
    for (const reason of [
      'idle',
      'credit',
      'volume_lost',
      'unschedulable',
      'disconnected',
      'max_runtime',
      'worker_drain',
    ]) {
      const text = stopReasonText(reason)
      expect(text).toBeTruthy()
      expect(text).not.toContain('workspace.stopReason')
    }
    expect(stopReasonText('cluster')).toContain('cluster')
  })

  test('restart uses batch restart and surfaces per-item failures instead of succeeding silently', async () => {
    const toastSuccess = vi.spyOn(toast, 'success').mockImplementation(() => '')
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const postSpy = vi.spyOn(api, 'POST')

    postSpy.mockResolvedValueOnce({
      data: { succeeded: ['ws-1'], failed: {} },
      response: new Response(null, { status: 200 }),
    } as never)

    const { actions, cleanup } = mountActions()
    try {
      await actions.restart.mutateAsync(sampleWorkspace())
      expect(postSpy).toHaveBeenCalledWith('/v1/workspaces/batch', {
        body: { ids: ['ws-1'], action: 'restart' },
      })
      expect(toastSuccess).toHaveBeenCalledTimes(1)
      expect(toastError).not.toHaveBeenCalled()

      postSpy.mockResolvedValueOnce({
        data: {
          succeeded: [],
          failed: { 'ws-1': { code: 'insufficient_credit', message: 'out of credit' } },
        },
        response: new Response(null, { status: 200 }),
      } as never)

      await expect(actions.restart.mutateAsync(sampleWorkspace())).rejects.toThrow('out of credit')
      expect(toastError).toHaveBeenCalledTimes(1)
      expect(toastError.mock.calls[0]?.flat().join(' ')).toContain('out of credit')
      expect(toastError.mock.calls[0]?.flat().join(' ')).not.toContain('HTTP')
    } finally {
      cleanup()
    }
  })

  test('confirmRemove awaits DELETE and returns false when deletion fails', async () => {
    vi.spyOn(confirmMod, 'confirm').mockResolvedValue(true)
    vi.spyOn(toast, 'error').mockImplementation(() => '')
    vi.spyOn(api, 'DELETE').mockResolvedValueOnce({
      error: { code: 'conflict', message: 'busy' },
      response: new Response(null, { status: 409 }),
    } as never)

    const { actions, cleanup } = mountActions()
    try {
      const removed = await actions.confirmRemove(sampleWorkspace())
      expect(removed).toBe(false)
    } finally {
      cleanup()
    }
  })
})
