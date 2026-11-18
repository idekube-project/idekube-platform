import { queryOptions, useQuery } from '@tanstack/vue-query'
import { computed, ref, watch } from 'vue'
import { api, unwrap } from '@/api/client'

const KEY = 'idekube.team'

function stored(): string {
  try {
    return localStorage.getItem(KEY) ?? ''
  } catch {
    return ''
  }
}

const chosen = ref(stored())
watch(chosen, (id) => {
  try {
    localStorage.setItem(KEY, id)
  } catch {
    // The choice only lasts this visit.
  }
})

export const myTeamsQuery = queryOptions({
  queryKey: ['teams', 'mine'],
  queryFn: () => unwrap(api.GET('/v1/teams', { params: { query: { limit: 500 } } })),
  select: (page) => page.items,
  staleTime: 30_000,
})

export function useTeamDetail(id: () => string | undefined, refetchInterval?: number) {
  const key = computed(id)
  return useQuery({
    queryKey: ['teams', 'detail', key],
    queryFn: () =>
      unwrap(api.GET('/v1/teams/{team_id}', { params: { path: { team_id: key.value! } } })),
    enabled: () => !!key.value,
    refetchInterval,
  })
}

const RANK = { owner: 4, admin: 3, member: 2, viewer: 1 } as const
export type TeamRole = keyof typeof RANK
export const atLeast = (role: TeamRole | null | undefined, wanted: TeamRole) =>
  !!role && RANK[role] >= RANK[wanted]

// The team the pages work in: the last one chosen, else the personal team.
export function useTeam() {
  const { data: teams } = useQuery(myTeamsQuery)
  const current = computed(
    () => teams.value?.find(({ id }) => id === chosen.value) ?? teams.value?.[0],
  )
  const select = (id: string) => (chosen.value = id)
  const creatable = computed(
    () => teams.value?.filter(({ my_role }) => atLeast(my_role, 'member')) ?? [],
  )
  return { teams, current, select, creatable }
}
