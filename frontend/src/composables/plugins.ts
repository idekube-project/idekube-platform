import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { metaQuery } from '@/api/query'
import { plugins } from '@/plugins'
import type { SlotName } from '@/plugins/types'

/** The plugins that are on, and what each tells the UI. */
export function usePlugins() {
  const { data: meta } = useQuery(metaQuery)
  const enabled = computed(() => plugins.filter(({ name }) => meta.value?.plugins.includes(name)))
  const parts = (slot: SlotName) =>
    enabled.value.flatMap(({ name, slots }) =>
      slots?.[slot] ? [{ plugin: name, component: slots[slot] }] : [],
    )
  const told = <T>(name: string) =>
    (meta.value as Record<string, unknown> | undefined)?.[name] as T | undefined
  return { enabled, parts, told }
}
