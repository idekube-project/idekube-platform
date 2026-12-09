import { queryOptions, useInfiniteQuery, useQueries, useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { computed, ref, toValue, watch, type MaybeRefOrGetter } from 'vue'
import { onSessionReset } from '@/api/auth'
import { ApiError, type Schemas } from '@/api/client'
import { apiInfiniteQuery, apiQuery } from '@/api/query'
import { useMe } from './me'

const KEY = 'idekube.team'

function stored(): string {
  try {
    return localStorage.getItem(KEY) ?? ''
  } catch {
    return ''
  }
}

// What is chosen: a team's id, or ALL, every team's resources at once,
// which only those who oversee every team see.
export const ALL = '*'
const chosen = ref(stored())
// The team last chosen, which what is created goes to while ALL is.
const last = ref(chosen.value === ALL ? '' : chosen.value)

/** Resets active team selection back to the signed-in account's personal default. */
export function resetTeamSelection() {
  chosen.value = ''
  last.value = ''
  try {
    localStorage.removeItem(KEY)
  } catch {
    // Storage unavailable.
  }
}

onSessionReset(resetTeamSelection)

watch(chosen, (id) => {
  if (id !== ALL) last.value = id
  try {
    if (id) localStorage.setItem(KEY, id)
    else localStorage.removeItem(KEY)
  } catch {
    // The choice only lasts this visit.
  }
})

export const myTeamsPageQuery = queryOptions({
  ...apiQuery('/v1/teams', () => ({ params: { query: { limit: 100 } } })),
  staleTime: 30_000,
})

export const myTeamsQuery = queryOptions({
  ...myTeamsPageQuery,
  select: (page) => page.items,
})

export function useTeamDetail(id: () => string | undefined, refetchInterval?: number) {
  const key = computed(id)
  return useQuery({
    ...apiQuery('/v1/teams/{team_id}', () => ({ params: { path: { team_id: key.value ?? '' } } })),
    enabled: () => !!key.value,
    refetchInterval,
  })
}

/** How long a team's workspaces may stay idle: its default, its most, the ceiling. */
export function useIdleLimits(id: () => string | undefined) {
  const key = computed(id)
  return useQuery({
    ...apiQuery('/v1/teams/{team_id}/idle', () => ({
      params: { path: { team_id: key.value ?? '' } },
    })),
    enabled: () => !!key.value,
  })
}

const RANK = { owner: 4, admin: 3, member: 2, viewer: 1 } as const
export type TeamRole = keyof typeof RANK
export const atLeast = (role: TeamRole | null | undefined, wanted: TeamRole) =>
  !!role && RANK[role] >= RANK[wanted]

export interface TeamSearchOptions {
  all?: MaybeRefOrGetter<boolean>
  kind?: MaybeRefOrGetter<'personal' | 'shared' | ''>
  creatableOnly?: boolean
  enabled?: MaybeRefOrGetter<boolean>
  pageSize?: number
}

/**
 * Server-side searchable and paginated list of teams so pickers scale past any
 * single-page limit.
 */
export function useTeamSearch(options: TeamSearchOptions = {}) {
  const pageSize = options.pageSize ?? 50
  const search = ref('')
  const debounced = refDebounced(search, 200)
  const query = useInfiniteQuery({
    ...apiInfiniteQuery(
      '/v1/teams',
      () => ({
        params: {
          query: {
            q: debounced.value || undefined,
            all: toValue(options.all) || undefined,
            kind: toValue(options.kind) || undefined,
          },
        },
      }),
      pageSize,
    ),
    enabled: computed(() => toValue(options.enabled) ?? true),
    staleTime: 30_000,
  })

  const items = computed<Schemas['TeamOut'][]>(() => {
    const seen = new Set<string>()
    const merged: Schemas['TeamOut'][] = []
    for (const page of query.data.value?.pages ?? []) {
      for (const item of page.items) {
        if (seen.has(item.id)) continue
        if (options.creatableOnly && !atLeast(item.my_role, 'member')) continue
        seen.add(item.id)
        merged.push(item)
      }
    }
    return merged
  })

  return {
    search,
    items,
    total: computed(() => query.data.value?.pages[0]?.total ?? 0),
    hasMore: computed(() => !!query.hasNextPage.value),
    loading: computed(() => query.isFetching.value),
    error: computed(() => query.error.value),
    refetch: () => query.refetch(),
    loadMore: () => {
      if (query.hasNextPage.value && !query.isFetchingNextPage.value) void query.fetchNextPage()
    },
  }
}

/**
 * Resolves the caller's role in any team, checking the cached first page of
 * `myTeamsPageQuery` first and fetching `GET /v1/teams/{id}` on demand when the
 * caller belongs to more teams than the initial page holds.
 */
export function useTeamRoles() {
  const { data: teamsPage } = useQuery(myTeamsPageQuery)
  const missing = ref<string[]>([])
  const requested = new Set<string>()
  const truncated = computed(
    () => teamsPage.value !== undefined && teamsPage.value.total > teamsPage.value.items.length,
  )
  const details = useQueries({
    queries: computed(() =>
      missing.value.map((team_id) => ({
        ...apiQuery('/v1/teams/{team_id}', () => ({ params: { path: { team_id } } })),
        staleTime: 30_000,
        retry: false,
      })),
    ),
  })

  const resolved = computed(() => {
    const map = new Map<string, TeamRole | null>()
    for (const team of teamsPage.value?.items ?? []) map.set(team.id, team.my_role)
    missing.value.forEach((id, index) => {
      const result = details.value[index]
      if (result?.data) map.set(id, result.data.my_role)
      else if (result?.isError) map.set(id, null)
    })
    return map
  })

  const roleOf = (teamId: string | undefined): TeamRole | null | undefined => {
    if (!teamId) return undefined
    const known = resolved.value.get(teamId)
    if (known !== undefined) return known
    if (truncated.value && !requested.has(teamId)) {
      requested.add(teamId)
      queueMicrotask(() => {
        if (!missing.value.includes(teamId)) missing.value = [...missing.value, teamId]
      })
    }
    return undefined
  }

  return { roleOf, truncated }
}

// The team the pages work in: the last one chosen, else the personal team.
// everyone is whether they show every team's resources instead, for those
// who oversee them all; current is still the team what is made goes to.
export function useTeam() {
  const { data: teamsPage, isPending: loading } = useQuery(myTeamsPageQuery)
  const teams = computed(() => teamsPage.value?.items)
  const hasMore = computed(
    () => (teamsPage.value?.total ?? 0) > (teamsPage.value?.items.length ?? 0),
  )
  const missingSelectedId = computed(() =>
    last.value && teams.value && !teams.value.some(({ id }) => id === last.value)
      ? last.value
      : undefined,
  )
  const detailQuery = useTeamDetail(() => missingSelectedId.value)
  const selectedDetail = detailQuery.data
  // If a persisted team selection no longer exists or is inaccessible, clear it
  // instead of probing GET /v1/teams/{id} on every render.
  watch([missingSelectedId, () => detailQuery.error.value], ([id, error]) => {
    if (!id || !error) return
    if (error instanceof ApiError && (error.status === 404 || error.status === 403)) {
      if (chosen.value === id) chosen.value = ''
      if (last.value === id) last.value = ''
      try {
        localStorage.removeItem(KEY)
      } catch {
        // Storage unavailable.
      }
    }
  })
  const { can } = useMe()
  const overseer = computed(
    () =>
      can('workspace:read') ||
      can('workspace:maintain') ||
      can('workspace:manage') ||
      can('storage:read') ||
      can('storage:maintain') ||
      can('storage:manage'),
  )
  const everyone = computed(() => chosen.value === ALL && overseer.value)
  const current = computed<Schemas['TeamOut'] | undefined>(() => {
    const fromPage = teams.value?.find(({ id }) => id === last.value)
    if (fromPage) return fromPage
    const detail = selectedDetail.value
    if (detail && detail.id === last.value) {
      return {
        id: detail.id,
        name: detail.name,
        description: detail.description,
        personal: detail.personal,
        members: detail.members,
        my_role: detail.my_role,
        created_at: detail.created_at,
      }
    }
    return teams.value?.[0]
  })
  const select = (id: string) => (chosen.value = id)
  const creatable = computed(
    () => teams.value?.filter(({ my_role }) => atLeast(my_role, 'member')) ?? [],
  )
  return { teams, hasMore, loading, current, select, creatable, overseer, everyone }
}

/**
 * Capabilities on a workspace or cluster:
 * - `canAccess`: open/connect/SSH, read files/tasks/variables, edit config/mounts/network/repos.
 * - `canMaintain`: operational lifecycle only (start, stop, delete).
 */
export function useWorkspaceAccess() {
  const { me, can } = useMe()
  const { roleOf } = useTeamRoles()
  const canAccess = (resource: { team_id: string; created_by?: string | null }) => {
    if (can('workspace:manage') || can('team:manage')) return true
    const role = roleOf(resource.team_id)
    return (
      atLeast(role, 'admin') ||
      (atLeast(role, 'member') && (!resource.created_by || resource.created_by === me.value?.id))
    )
  }
  const canMaintain = (resource: { team_id: string; created_by?: string | null }) =>
    canAccess(resource) || can('workspace:maintain')
  return { canAccess, canMaintain }
}
