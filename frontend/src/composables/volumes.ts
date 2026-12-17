import { useInfiniteQuery, useQueries, useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { computed, ref, toValue, type MaybeRefOrGetter } from 'vue'
import { type Schemas } from '@/api/client'
import { apiInfiniteQuery, apiQuery } from '@/api/query'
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

export interface TeamVolumesOptions {
  sharedOnly?: boolean
  pageSize?: number
}

/**
 * Searchable and paginated list of volumes a team's workspaces may mount: its
 * own volumes and those shared with it.
 */
export function useTeamVolumes(team: () => string | undefined, options: TeamVolumesOptions = {}) {
  const pageSize = options.pageSize ?? 50
  const search = ref('')
  const debounced = refDebounced(search, 200)

  const pageQuery = (key: 'team_id' | 'shared_with') =>
    useInfiniteQuery({
      ...apiInfiniteQuery(
        '/v1/volumes',
        () => ({
          params: {
            query: {
              [key]: team(),
              all: true,
              q: debounced.value || undefined,
            },
          },
        }),
        pageSize,
      ),
      enabled: computed(() => !!team()),
    })

  const own = pageQuery('team_id')
  const shared = pageQuery('shared_with')

  const volumes = computed(() => {
    const seen = new Set<string>()
    const merged: Volume[] = []
    for (const source of [own.data.value, shared.data.value]) {
      for (const page of source?.pages ?? []) {
        for (const volume of page.items) {
          if (seen.has(volume.id)) continue
          if (options.sharedOnly && !volume.shared) continue
          seen.add(volume.id)
          merged.push(volume)
        }
      }
    }
    return merged
  })

  const hasMore = computed(() => !!own.hasNextPage.value || !!shared.hasNextPage.value)
  const loading = computed(() => own.isFetching.value || shared.isFetching.value)
  const error = computed(() => own.error.value ?? shared.error.value)

  function refetch() {
    return Promise.all([own.refetch(), shared.refetch()])
  }

  function loadMore() {
    if (own.hasNextPage.value && !own.isFetchingNextPage.value) void own.fetchNextPage()
    if (shared.hasNextPage.value && !shared.isFetchingNextPage.value) void shared.fetchNextPage()
  }

  return { search, volumes, hasMore, loading, error, refetch, loadMore }
}

/** Fetches volume details on demand for specific IDs not yet loaded in a list. */
export function useVolumesById(ids: MaybeRefOrGetter<string[]>) {
  const uniqueIds = computed(() => [...new Set(toValue(ids).filter(Boolean))])
  const queries = useQueries({
    queries: computed(() =>
      uniqueIds.value.map((volume_id) => ({
        ...apiQuery('/v1/volumes/{volume_id}', () => ({ params: { path: { volume_id } } })),
        staleTime: 30_000,
        retry: false,
      })),
    ),
  })
  return computed(() =>
    queries.value.map((q) => q.data).filter((v): v is Volume => v !== undefined),
  )
}

// The workspace filter includes archived mounts and volumes outside the
// team's first page. The API scopes all=true to the caller's permissions.
export function useWorkspaceMounts(
  workspace: () => Pick<Schemas['WorkspaceOut'], 'id' | 'mount_count'> | undefined,
  poll = false,
) {
  const {
    data: volumes,
    error,
    refetch,
  } = useQuery({
    ...apiQuery('/v1/volumes', () => ({
      params: { query: { workspace_id: workspace()?.id ?? '', all: true, limit: 100 } },
    })),
    select: (page) => page.items,
    enabled: () => !!workspace(),
    refetchInterval: poll ? 15_000 : false,
  })
  const attached = computed(() =>
    (volumes.value ?? [])
      .flatMap((volume) =>
        volume.mounts
          .filter(({ workspace_id }) => workspace_id === workspace()?.id)
          .map((mount) => ({ ...mount, volume })),
      )
      .sort((a, b) => a.mount_path.localeCompare(b.mount_path)),
  )
  const writable = computed(() =>
    attached.value
      .filter((mount) => !mount.read_only && !mount.volume.auto_delete)
      .map((mount) => ({ path: mount.mount_path, name: mount.volume.name })),
  )
  const incomplete = computed(() => {
    const count = workspace()?.mount_count
    return !!volumes.value && count != null && count !== attached.value.length
  })
  return { volumes, attached, writable, error, refetch, incomplete }
}
