import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { api, unwrap } from '@/api/client'

// The device classes the cluster offers, each a price tier.
export function useAccelerators() {
  const { data } = useQuery({
    queryKey: ['template-language'],
    queryFn: () => unwrap(api.GET('/v1/template-language')),
    staleTime: 60_000,
  })
  const classes = computed(() => data.value?.accelerators ?? [])
  const title = (name: string) =>
    classes.value.find((offered) => offered.name === name)?.title || name
  return { classes, title }
}
