<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { HardDrive, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { locationsQuery, metaQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import DataTable from '@/components/ui/DataTable.vue'
import IconButton from '@/components/ui/IconButton.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useTeam } from '@/composables/team'
import { useFilter, usePaging } from '@/composables/urlState'
import { relativeTime, size } from '@/lib/format'

type Volume = Schemas['VolumeOut']

const { t, locale } = useI18n()
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()
const { current } = useTeam()
const teamId = computed(() => current.value?.id)
const { data: meta } = useQuery(metaQuery)
const { data: locations } = useQuery(locationsQuery)
// Where it is, with its class, once there is a choice of either.
const placement = (volume: Schemas['VolumeOut']) =>
  [
    (meta.value?.volume_classes.length ?? 0) > 1 && className(volume.class),
    (locations.value?.length ?? 0) > 1 &&
      locations.value!.find(({ id }) => id === volume.worker_id)?.title,
  ]
    .filter(Boolean)
    .join(' · ')
const className = (name: string) =>
  meta.value?.volume_classes.find((offered) => offered.name === name)?.title ?? name

const { data, error, refetch } = useQuery({
  queryKey: ['volumes', q, teamId, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/volumes', {
        params: {
          query: {
            q: q.value || undefined,
            team_id: teamId.value,
            limit: pageSize,
            offset: offset.value,
          },
        },
      }),
    ),
  enabled: () => !!teamId.value,
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some((volume) => volume.phase === 'deleting') ? 3_000 : 15_000,
})
const { data: workspaceNames } = useQuery({
  queryKey: ['workspaces', 'names', teamId],
  queryFn: () =>
    unwrap(api.GET('/v1/workspaces', { params: { query: { limit: 500, team_id: teamId.value } } })),
  enabled: () => !!teamId.value,
  select: (list) => new Map(list.items.map((workspace) => [workspace.id, workspace.name])),
})

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'size', label: t('volume.size') },
  { key: 'attachment', label: t('volume.attachedTo') },
  { key: 'used', label: t('volume.lastUsed'), class: 'hidden lg:table-cell' },
  { key: 'phase', label: t('common.status'), class: 'hidden sm:table-cell' },
])
const workspaceName = (volume: Volume) =>
  workspaceNames.value?.get(volume.workspace_id ?? '') ?? volume.workspace_id

const remove = useAction(
  (volume: Volume) =>
    unwrap(api.DELETE('/v1/volumes/{volume_id}', { params: { path: { volume_id: volume.id } } })),
  { invalidate: ['volumes', 'teams'], success: ({ name }) => t('volume.deleted', { name }) },
)
async function confirmRemove(volume: Volume) {
  const confirmed = await confirm({
    title: t('volume.deleteTitle', { name: volume.name }),
    body: t('volume.deleteBody'),
    action: t('volume.delete'),
  })
  if (confirmed) remove.mutate(volume)
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(volume) => volume.id"
    :row-label="(volume) => volume.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!q"
    @retry="refetch()"
    @reset="q = ''"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('volume.search')" />
      <Button :as="RouterLink" :to="{ name: 'volume-new' }" variant="primary" class="ml-auto">
        <Plus />{{ t('volume.create') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <span class="flex items-center gap-2 font-medium">
        {{ row.name }}
        <Badge v-if="row.auto_delete">{{ t('volume.home') }}</Badge>
      </span>
    </template>
    <template #cell-size="{ row }">
      <span class="whitespace-nowrap tabular-nums">{{ size(row.size_mb, locale) }}</span>
      <span v-if="placement(row)" class="text-muted block text-xs">{{ placement(row) }}</span>
    </template>
    <template #cell-used="{ row }">
      <span class="text-muted whitespace-nowrap">{{ relativeTime(row.last_used_at, locale) }}</span>
    </template>
    <template #cell-attachment="{ row }">
      <template v-if="row.workspace_id">
        <RouterLink
          :to="{ name: 'workspaces', query: { ws: row.workspace_id } }"
          class="hover:text-brand-text font-medium hover:underline"
        >
          {{ workspaceName(row) }}
        </RouterLink>
        <p class="text-muted font-mono text-xs">{{ row.mount_path }}</p>
      </template>
      <span v-else class="text-muted">{{ t('volume.detachedState') }}</span>
    </template>
    <template #cell-phase="{ row }">
      <PhaseBadge :phase="row.phase" />
      <p
        v-if="row.status_message"
        class="text-muted mt-1 max-w-64 truncate text-xs"
        :title="row.status_message"
      >
        {{ row.status_message }}
      </p>
    </template>
    <template #actions="{ row }">
      <template v-if="row.phase !== 'deleting'">
        <IconButton
          :as="RouterLink"
          :to="{ name: 'volume-edit', params: { id: row.id } }"
          :label="t('common.edit')"
        >
          <Pencil />
        </IconButton>
        <IconButton
          :label="t('common.delete')"
          :blocked="
            row.workspace_id
              ? t('volume.deleteBlocked', { workspace: workspaceName(row) })
              : undefined
          "
          @click="confirmRemove(row)"
        >
          <Trash2 />
        </IconButton>
      </template>
    </template>
    <template #empty>
      <State :icon="HardDrive" :title="t('volume.emptyTitle')" :body="t('volume.emptyBody')" />
    </template>
  </DataTable>
</template>
