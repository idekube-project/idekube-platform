import { useMutation, useQueryClient } from '@tanstack/vue-query'
import type { Schemas } from '@/api/client'
import { queriesOf, type Resource } from '@/api/query'
import { i18n } from '@/i18n'
import { bodyText, errorText } from '@/i18n/errors'
import { toast } from './toast'

interface ActionOptions<V> {
  /** What the action changes, whose queries are fetched again before it is done. */
  invalidate: Resource[]
  success?: (variables: V) => string
  done?: () => void
}

export function useAction<V = void, R = unknown>(
  run: (variables: V) => Promise<R>,
  { invalidate, success, done }: ActionOptions<V>,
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
    onError: (error) => {
      toast.error(errorText(error))
      return refetch()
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
