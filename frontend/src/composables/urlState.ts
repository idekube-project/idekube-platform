import { computed } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw, type Router } from 'vue-router'

// Writes made before the previous navigation settles must build on it, not on the stale route.
const queued = new WeakMap<Router, LocationQueryRaw>()

function patch(router: Router, changes: LocationQueryRaw) {
  const next: LocationQueryRaw = {
    ...(queued.get(router) ?? router.currentRoute.value.query),
    ...changes,
  }
  queued.set(router, next)
  router.replace({ query: next }).finally(() => {
    if (queued.get(router) === next) queued.delete(router)
  })
}

export function useQueryParam(name: string, { resetsPage = false } = {}) {
  const route = useRoute()
  const router = useRouter()
  return computed<string>({
    get: () => String(route.query[name] ?? ''),
    set: (value) =>
      patch(router, { ...(resetsPage && { page: undefined }), [name]: value || undefined }),
  })
}

export const useFilter = (name: string) => useQueryParam(name, { resetsPage: true })

export function usePaging(pageSize = 20) {
  const param = useQueryParam('page')
  const page = computed<number>({
    get: () => Math.max(1, Number(param.value) || 1),
    set: (value) => (param.value = value > 1 ? String(value) : ''),
  })
  return { page, pageSize, offset: computed(() => (page.value - 1) * pageSize) }
}
