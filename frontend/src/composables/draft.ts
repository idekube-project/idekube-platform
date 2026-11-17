import { computed, ref, watch, type Ref } from 'vue'
import { clone } from '@/lib/schemaForm'

// A form's working copy: taken once when `initial` first resolves, dirty until settled.
export function useDraft<T>(initial: () => T | undefined) {
  const draft = ref<T>() as Ref<T | undefined>
  const baseline = ref('')
  const settle = () => (baseline.value = JSON.stringify(draft.value))

  watch(
    initial,
    (value) => {
      if (value === undefined || draft.value !== undefined) return
      draft.value = clone(value)
      settle()
    },
    { immediate: true },
  )
  const dirty = computed(
    () => draft.value !== undefined && JSON.stringify(draft.value) !== baseline.value,
  )
  return { draft, dirty, settle }
}
