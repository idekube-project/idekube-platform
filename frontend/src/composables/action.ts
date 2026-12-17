import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { ApiError, type Schemas } from '@/api/client'
import { queriesOf, type Resource } from '@/api/query'
import { i18n } from '@/i18n'
import { bodyText, diagnosticText, errorText } from '@/i18n/errors'
import { toast } from './toast'

interface ActionOptions<V> {
  /** What the action changes, whose queries are fetched again before it is done. */
  invalidate: Resource[]
  /** Also refetch the invalidated resources if the action fails (e.g. optimistic rollback). */
  invalidateOnError?: boolean
  success?: (variables: V) => string
  done?: () => void
  diagnostics?: boolean
  onError?: (error: unknown, variables: V) => void
}

function isSilentCancel(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  if ((error as { cancelled?: unknown }).cancelled === true) return true
  if (error instanceof ApiError && error.code === 'reauth_cancelled') return true
  if (error instanceof Error && error.name === 'ReauthCancelledError') return true
  return false
}

export function useAction<V = void, R = unknown>(
  run: (variables: V) => Promise<R>,
  { invalidate, invalidateOnError, success, done, onError, diagnostics }: ActionOptions<V>,
) {
  const queryClient = useQueryClient()
  const refetch = () => queryClient.invalidateQueries(queriesOf(...invalidate))
  return useMutation({
    mutationFn: run,
    // What comes next, e.g. the page it goes back to, shows what the action
    // made true, not what the cache held before it.
    onSuccess: async (_, variables) => {
      await refetch()
      if (success) toast.success(success(variables))
      done?.()
    },
    onError: (error, variables) => {
      onError?.(error, variables)
      if (invalidateOnError) void refetch()
      if (isSilentCancel(error)) return
      if (diagnostics) {
        const [title, ...lines] = diagnosticText(error).split('\n')
        toast.error(title!, lines)
      } else toast.error(errorText(error))
    },
  })
}

export function reportBatch(
  result: Schemas['BatchResult'],
  action: string,
  nameOf: (id: string) => string,
) {
  const { t } = i18n.global
  const failed = Object.entries(result.failed)
  const done = t(`batch.${action}`, result.succeeded.length)
  if (!failed.length) return toast.success(done)
  toast.error(
    `${done} · ${t('batch.failed', failed.length)}`,
    failed.map(([id, body]) => `${nameOf(id)}: ${bodyText(body)}`),
  )
}
