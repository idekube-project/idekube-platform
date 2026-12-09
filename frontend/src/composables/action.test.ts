// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h } from 'vue'
import { ApiError } from '@/api/client'
import { loadLocale } from '@/i18n'
import { useAction } from './action'
import { toast } from './toast'

function mountAction<V>(
  run: (variables: V) => Promise<unknown>,
  options: Parameters<typeof useAction<V>>[1],
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
  let action!: ReturnType<typeof useAction<V>>

  const host = document.createElement('div')
  const app = createApp(
    defineComponent({
      setup() {
        action = useAction(run, options)
        return () => h('div')
      },
    }),
  )
  app.use(VueQueryPlugin, { queryClient })
  app.mount(host)

  return {
    action,
    invalidateSpy,
    cleanup: () => app.unmount(),
  }
}

describe('useAction', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('runs onError rollback and invalidates on error when invalidateOnError is true', async () => {
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const rollback = vi.fn()
    const failure = new ApiError('plugin_required', 'required', 409)
    const { action, invalidateSpy, cleanup } = mountAction<{ name: string }>(
      async () => {
        throw failure
      },
      {
        invalidate: ['plugins'],
        invalidateOnError: true,
        onError: rollback,
      },
    )

    try {
      await expect(action.mutateAsync({ name: 'git' })).rejects.toThrow(failure)
      expect(rollback).toHaveBeenCalledWith(failure, { name: 'git' })
      expect(invalidateSpy).toHaveBeenCalledTimes(1)
      expect(toastError).toHaveBeenCalledTimes(1)
    } finally {
      cleanup()
    }
  })

  test('suppresses error toast on silent reauth cancellation while still calling onError', async () => {
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const onError = vi.fn()

    class ReauthCancelledError extends Error {
      readonly cancelled = true
      constructor() {
        super('reauth cancelled')
        this.name = 'ReauthCancelledError'
      }
    }

    const cancelledErr = new ReauthCancelledError()
    const { action, cleanup } = mountAction(
      async () => {
        throw cancelledErr
      },
      {
        invalidate: ['users'],
        onError,
      },
    )

    try {
      await expect(action.mutateAsync()).rejects.toThrow(cancelledErr)
      expect(onError).toHaveBeenCalledWith(cancelledErr, undefined)
      expect(toastError).not.toHaveBeenCalled()
    } finally {
      cleanup()
    }
  })
})
