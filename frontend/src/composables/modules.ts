import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { metaQuery } from '@/api/query'
import { modules } from '@/modules'
import type { SlotName } from '@/modules/types'

/** The modules whose UI is shown, a plugin's while it is on, and what each tells the UI. */
export function useModules() {
  const { data: meta } = useQuery(metaQuery)
  const enabled = computed(() =>
    modules.filter(({ name, plugin }) => !plugin || meta.value?.plugins.includes(name)),
  )
  const parts = (slot: SlotName) =>
    enabled.value.flatMap(({ name, plugin, slots }) =>
      slots?.[slot] ? [{ module: name, plugin, component: slots[slot] }] : [],
    )
  const told = <T>(name: string) =>
    (meta.value as Record<string, unknown> | undefined)?.[name] as T | undefined
  return { enabled, parts, told }
}
