import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import type { Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { atLeast, type TeamRole } from '@/composables/team'

type Volume = Schemas['VolumeOut']
export type ShareAccess = Schemas['ShareOut']['access']

export interface AccessContext {
  userId?: string
  teamRole?: TeamRole | null
  manageAll?: boolean
}

/** Whether the user owns or administers the volume directly in its team. */
export const isVolumeOwner = (volume: Volume, ctx?: AccessContext) =>
  !!ctx?.manageAll ||
  (atLeast(ctx?.teamRole, 'member') &&
    (!volume.created_by || volume.created_by === ctx?.userId || atLeast(ctx?.teamRole, 'admin')))

/**
 * How a volume is shared with a team for the given user: ro, rw, clone, or
 * undefined when the user has direct ownership/admin access in the volume's
 * own team (or when no share applies).
 */
export const sharedAccess = (
  volume: Volume,
  team: string | undefined,
  ctx?: AccessContext,
): ShareAccess | undefined => {
  if (!team) return undefined
  if (volume.team_id === team && ctx && isVolumeOwner(volume, ctx)) return undefined
  return volume.shares.find(({ team_id }) => team_id === team)?.access
}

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
