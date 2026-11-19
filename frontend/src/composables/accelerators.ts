import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { apiQuery } from '@/api/query'

// The device classes the cluster offers, each a price tier.
export function useAccelerators() {
  const { data } = useQuery({
    ...apiQuery('/v1/template-language'),
    staleTime: 60_000,
  })
  const classes = computed(() => data.value?.accelerators ?? [])
  const title = (name: string) =>
    classes.value.find((offered) => offered.name === name)?.title || name
  return { classes, title }
}
