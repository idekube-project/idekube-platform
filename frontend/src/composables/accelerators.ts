import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { apiQuery, locationsQuery } from '@/api/query'

export interface ClusterOffer {
  id: string
  title: string
  available: number
  total: number
  known: boolean
  online: boolean
  accepting: boolean
}

export interface AcceleratorAvailability {
  known: boolean
  available: number
  total: number
  clusters: ClusterOffer[]
}

// The device classes offered across workers, with titles and live capacity.
export function useAccelerators() {
  const { data } = useQuery({
    ...apiQuery('/v1/template-language'),
    staleTime: 60_000,
  })
  const { data: locations } = useQuery(locationsQuery)

  const classes = computed(() => {
    const listed = data.value?.accelerators ?? []
    if (listed.length) return listed
    const seen = new Map<string, { name: string; title: string }>()
    for (const loc of locations.value ?? []) {
      for (const detail of loc.accelerator_details ?? []) {
        if (!seen.has(detail.name))
          seen.set(detail.name, { name: detail.name, title: detail.title })
      }
    }
    return [...seen.values()]
  })

  const title = (name: string) => {
    const fromTemplate = classes.value.find((offered) => offered.name === name)?.title
    if (fromTemplate) return fromTemplate
    for (const loc of locations.value ?? []) {
      const detail = loc.accelerator_details?.find((d) => d.name === name)
      if (detail?.title) return detail.title
    }
    return name
  }

  const availability = (name: string, workerId?: string): AcceleratorAvailability => {
    const all = locations.value ?? []
    const scope = workerId
      ? all.filter((loc) => loc.id === workerId)
      : all.filter((loc) => loc.accepting)
    const clusters: ClusterOffer[] = []
    let known = false
    let available = 0
    let total = 0
    for (const loc of scope) {
      const detail = loc.accelerator_details?.find((d) => d.name === name)
      if (!detail && !loc.accelerators.includes(name)) continue
      const offer: ClusterOffer = {
        id: loc.id,
        title: loc.title || loc.name,
        available: detail?.available ?? 0,
        total: detail?.total ?? 0,
        known: detail?.known ?? false,
        online: loc.online,
        accepting: loc.accepting,
      }
      clusters.push(offer)
      if (offer.known) {
        known = true
        available += offer.available
        total += offer.total
      }
    }
    return { known, available, total, clusters }
  }

  const commonWorkers = (classNames: string[]) => {
    const unique = [...new Set(classNames.filter(Boolean))]
    if (!unique.length) return []
    return (locations.value ?? []).filter(
      (loc) => loc.accepting && unique.every((name) => loc.accelerators.includes(name)),
    )
  }

  return { classes, locations, title, availability, commonWorkers }
}
