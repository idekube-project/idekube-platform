import { useInfiniteQuery, useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { computed, ref, shallowReactive, toValue, watch, type MaybeRefOrGetter } from 'vue'
import { type Schemas } from '@/api/client'
import { apiInfiniteQuery, apiQuery } from '@/api/query'

export type UsableTemplate = Schemas['TemplateOut']

/**
 * Searchable and paginated catalog of published usable templates, keeping any
 * seen or deep-linked template resolved even beyond page 1 or during searches.
 */
export function useUsableTemplates(
  enabled: MaybeRefOrGetter<boolean> = true,
  initialId?: MaybeRefOrGetter<string | undefined>,
  pageSize = 50,
) {
  const search = ref('')
  const debounced = refDebounced(search, 200)
  const isEnabled = computed(() => toValue(enabled))
  const requestedId = computed(() => toValue(initialId) || '')

  const query = useInfiniteQuery({
    ...apiInfiniteQuery(
      '/v1/templates',
      () => ({
        params: {
          query: {
            scope: 'usable',
            q: debounced.value || undefined,
          },
        },
      }),
      pageSize,
    ),
    enabled: isEnabled,
  })

  const known = shallowReactive(new Map<string, UsableTemplate>())
  const listed = computed<UsableTemplate[]>(() => {
    const seen = new Set<string>()
    const items: UsableTemplate[] = []
    for (const page of query.data.value?.pages ?? []) {
      for (const tpl of page.items) {
        if (!tpl.published || seen.has(tpl.id)) continue
        seen.add(tpl.id)
        items.push(tpl)
      }
    }
    return items
  })
  watch(
    listed,
    (items) => {
      for (const item of items) known.set(item.id, item)
    },
    { immediate: true },
  )

  const needsDirect = computed(
    () =>
      isEnabled.value &&
      !!requestedId.value &&
      query.isFetched.value &&
      !known.has(requestedId.value),
  )
  const direct = useQuery({
    ...apiQuery('/v1/templates/{template_id}', () => ({
      params: { path: { template_id: requestedId.value } },
    })),
    enabled: needsDirect,
    retry: false,
  })
  watch(
    () => direct.data.value,
    (tpl) => {
      if (tpl?.published && tpl.enabled) known.set(tpl.id, tpl)
    },
    { immediate: true },
  )

  const options = computed<UsableTemplate[]>(() => {
    const items = listed.value
    const extra =
      direct.data.value?.published && direct.data.value.enabled ? direct.data.value : undefined
    if (extra && !debounced.value && !items.some((tpl) => tpl.id === extra.id)) {
      return [extra, ...items]
    }
    return items
  })

  const error = computed(() => query.error.value)
  const refetch = () => query.refetch()

  const ready = computed(
    () =>
      query.isFetched.value &&
      (!needsDirect.value || direct.isFetched.value || direct.isError.value),
  )

  const requestedUnavailable = computed(
    () => ready.value && !error.value && !!requestedId.value && !known.has(requestedId.value),
  )

  const preferred = computed<UsableTemplate | undefined>(
    () => (requestedId.value ? known.get(requestedId.value) : undefined) ?? options.value[0],
  )

  const byId = (id: string | undefined) =>
    id ? (known.get(id) ?? options.value.find((tpl) => tpl.id === id)) : undefined

  const total = computed(() => query.data.value?.pages[0]?.total ?? 0)
  const hasMore = computed(() => !!query.hasNextPage.value)
  const loading = computed(() => query.isFetching.value)
  const loadingMore = computed(() => query.isFetchingNextPage.value)
  const loadMore = () => {
    if (query.hasNextPage.value && !query.isFetchingNextPage.value) void query.fetchNextPage()
  }

  const setSearch = (value: string) => {
    search.value = value
  }

  return {
    search,
    setSearch,
    options,
    ready,
    error,
    refetch,
    requestedUnavailable,
    preferred,
    byId,
    total,
    hasMore,
    loading,
    loadingMore,
    loadMore,
  }
}

export type UsableTemplatesHandle = ReturnType<typeof useUsableTemplates>
