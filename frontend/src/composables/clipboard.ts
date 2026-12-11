import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { toast } from '@/composables/toast'
import { copyText } from '@/lib/clipboard'

export type ClipboardState<K extends string | number = string> =
  | { status: 'idle' }
  | { status: 'copied'; key: K; announcement: string }
  | { status: 'failed'; announcement: string }

export interface CopyOptions<K extends string | number = string> {
  key?: K
  container?: HTMLElement | null
  successMessage?: string
  toastOnSuccess?: boolean
}

export function useClipboardFeedback<K extends string | number = string>(timeoutMs = 2000) {
  const { t } = useI18n()
  const state = ref<ClipboardState<K>>({ status: 'idle' })
  let resetTimer: ReturnType<typeof setTimeout> | undefined

  function clearTimer() {
    if (resetTimer !== undefined) {
      clearTimeout(resetTimer)
      resetTimer = undefined
    }
  }

  function reset() {
    clearTimer()
    state.value = { status: 'idle' }
  }

  async function copy(text: string, options: CopyOptions<K> = {}): Promise<boolean> {
    const ok = await copyText(text, options.container)
    clearTimer()
    if (ok) {
      const message = options.successMessage ?? t('common.copied')
      state.value = {
        status: 'copied',
        key: (options.key ?? ('' as K)) as K,
        announcement: message,
      }
      if (options.toastOnSuccess) toast.success(message)
      resetTimer = setTimeout(() => {
        resetTimer = undefined
        state.value = { status: 'idle' }
      }, timeoutMs)
    } else {
      const message = t('common.copyFailed')
      state.value = { status: 'failed', announcement: message }
      toast.error(message)
    }
    return ok
  }

  onBeforeUnmount(clearTimer)

  const copied = computed(() => state.value.status === 'copied')
  const copiedKey = computed<K | null>(() =>
    state.value.status === 'copied' ? (state.value.key as K) : null,
  )
  const announcement = computed(() =>
    state.value.status === 'idle' ? '' : state.value.announcement,
  )

  return { state, copied, copiedKey, announcement, copy, reset }
}
