import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import type { Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'

type Volume = Schemas['VolumeOut']

/** How a volume of another team is shared with a team: ro, rw, or not at all. */
export const sharedAccess = (volume: Volume, team: string | undefined) =>
  volume.team_id === team
    ? undefined
    : volume.shares.find(({ team_id }) => team_id === team)?.access

/** The volumes a team's workspaces may mount: its own, and those shared with it. */
export function useTeamVolumes(team: () => string | undefined) {
  const query = (key: 'team_id' | 'shared_with') =>
    useQuery({
      ...apiQuery('/v1/volumes', () => ({ params: { query: { [key]: team(), limit: 200 } } })),
      select: (page) => page.items,
      enabled: () => !!team(),
    })
  const own = query('team_id')
  const shared = query('shared_with')
  return computed(() => {
    const mine = own.data.value ?? []
    return [
      ...mine,
      ...(shared.data.value ?? []).filter((v) => !mine.some(({ id }) => id === v.id)),
    ]
  })
}
