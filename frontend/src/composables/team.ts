import { queryOptions, useQuery } from '@tanstack/vue-query'
import { computed, ref, watch } from 'vue'
import { apiQuery } from '@/api/query'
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
watch(chosen, (id) => {
  if (id !== ALL) last.value = id
  try {
    localStorage.setItem(KEY, id)
  } catch {
    // The choice only lasts this visit.
  }
})

export const myTeamsQuery = queryOptions({
  ...apiQuery('/v1/teams', () => ({ params: { query: { limit: 500 } } })),
  select: (page) => page.items,
  staleTime: 30_000,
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

// The team the pages work in: the last one chosen, else the personal team.
// everyone is whether they show every team's resources instead, for those
// who oversee them all; current is still the team what is made goes to.
export function useTeam() {
  const { data: teams } = useQuery(myTeamsQuery)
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
  const current = computed(
    () => teams.value?.find(({ id }) => id === last.value) ?? teams.value?.[0],
  )
  const select = (id: string) => (chosen.value = id)
  const creatable = computed(
    () => teams.value?.filter(({ my_role }) => atLeast(my_role, 'member')) ?? [],
  )
  return { teams, current, select, creatable, overseer, everyone }
}

/**
 * Capabilities on a workspace or cluster:
 * - `canAccess`: open/connect/SSH, read files/tasks/variables, edit config/mounts/network/repos.
 * - `canMaintain`: operational lifecycle only (start, stop, delete).
 */
export function useWorkspaceAccess() {
  const { me, can } = useMe()
  const { teams } = useTeam()
  const canAccess = (resource: { team_id: string; created_by?: string | null }) => {
    if (can('workspace:manage') || can('team:manage')) return true
    const role = teams.value?.find(({ id }) => id === resource.team_id)?.my_role
    return (
      atLeast(role, 'admin') ||
      (atLeast(role, 'member') && (!resource.created_by || resource.created_by === me.value?.id))
    )
  }
  const canMaintain = (resource: { team_id: string; created_by?: string | null }) =>
    canAccess(resource) || can('workspace:maintain')
  return { canAccess, canMaintain }
}
