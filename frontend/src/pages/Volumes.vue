<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import {
  Archive,
  ArchiveRestore,
  Ban,
  Copy,
  HardDrive,
  Pencil,
  Plus,
  RotateCcw,
  Trash2,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { locationsQuery, metaQuery, apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import CloneDialog from '@/components/volume/CloneDialog.vue'
import RestoreVolumeDialog from '@/components/volume/RestoreVolumeDialog.vue'
import StatusNote from '@/components/StatusNote.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import Segmented from '@/components/common/Segmented.vue'
import IconButton from '@/components/common/IconButton.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import State from '@/components/common/State.vue'
import { reportBatch, useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { atLeast, useTeam } from '@/composables/team'
import { useFilter, usePaging } from '@/composables/urlState'
import {
  isVolumeOwner,
  sharedAccess,
  type AccessContext,
  type ShareAccess,
} from '@/composables/volumes'
import { relativeTime, size } from '@/lib/format'

type Volume = Schemas['VolumeOut']

const { t, locale } = useI18n()
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()
const { me, can } = useMe()
const { current, teams, everyone } = useTeam()
// Active volumes of the team, volumes shared with it, or archived volumes.
const view = useFilter('view')
const archivedView = computed(() => view.value === 'archived')
const sharedView = computed(() => view.value === 'shared' && !everyone.value)
const teamId = computed(() => (everyone.value || sharedView.value ? undefined : current.value?.id))
const { data: meta } = useQuery(metaQuery)
const { data: locations } = useQuery(locationsQuery)
// Where it is, with its class, once there is a choice of either.
const placement = (volume: Schemas['VolumeOut']) =>
  [
    (meta.value?.worker.volume_classes.length ?? 0) > 1 && className(volume.class),
    (locations.value?.length ?? 0) > 1 &&
      volume.worker_id &&
      locations.value!.find(({ id }) => id === volume.worker_id)?.title,
  ]
    .filter(Boolean)
    .join(' · ')
const className = (name: string) =>
  meta.value?.worker.volume_classes.find((offered) => offered.name === name)?.title ?? name

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: {
      query: {
        q: q.value || undefined,
        team_id: teamId.value,
        shared_with: sharedView.value ? current.value?.id : undefined,
        all: everyone.value,
        archived: archivedView.value ? 'only' : 'exclude',
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  enabled: () => everyone.value || !!current.value,
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some((volume) =>
      ['deleting', 'archiving', 'restoring'].includes(volume.phase),
    )
      ? 3_000
      : 15_000,
})
// The volume a clone is being made of, and the volumes being restored.
const cloning = ref<Volume>()
const restoring = ref<Volume[]>([])
const restoringBatch = ref(false)

const accessCtx = (volume: Volume): AccessContext => ({
  userId: me.value?.id,
  teamRole: teams.value?.find(({ id }) => id === volume.team_id)?.my_role,
  manageAll: can('storage:manage') || can('team:manage'),
})
const canManage = (volume: Volume) => isVolumeOwner(volume, accessCtx(volume))
const canMaintain = (volume: Volume) => canManage(volume) || can('storage:maintain')
const canClone = (volume: Volume) =>
  canManage(volume) ||
  volume.shares.some(({ team_id }) =>
    teams.value?.some((team) => team.id === team_id && atLeast(team.my_role, 'member')),
  )
const rowShareAccess = (volume: Volume): ShareAccess | undefined => {
  if (everyone.value || !current.value) return undefined
  if (sharedView.value) {
    return volume.shares.find(({ team_id }) => team_id === current.value!.id)?.access
  }
  return sharedAccess(volume, current.value.id, accessCtx(volume))
}
const shareLabel = (access: ShareAccess) =>
  access === 'ro'
    ? t('volume.share.ro')
    : access === 'rw'
      ? t('volume.share.rw')
      : t('volume.share.clone')

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  ...(everyone.value || sharedView.value ? [{ key: 'team', label: t('team.label') }] : []),
  { key: 'size', label: t('volume.size') },
  { key: 'attachment', label: t('volume.attachedTo') },
  { key: 'used', label: t('volume.lastUsed'), class: 'hidden lg:table-cell' },
  { key: 'phase', label: t('common.status'), class: 'hidden sm:table-cell' },
])

const remove = useAction(
  (volume: Volume) =>
    unwrap(api.DELETE('/v1/volumes/{volume_id}', { params: { path: { volume_id: volume.id } } })),
  { invalidate: ['volumes', 'teams'], success: ({ name }) => t('volume.deleted', { name }) },
)
const recreate = useAction(
  (volume: Volume) =>
    unwrap(
      api.POST('/v1/volumes/{volume_id}/recreate', { params: { path: { volume_id: volume.id } } }),
    ),
  { invalidate: ['volumes'], success: ({ name }) => t('volume.recreated', { name }) },
)
async function confirmRecreate(volume: Volume) {
  const confirmed = await confirm({
    title: t('volume.recreateTitle', { name: volume.name }),
    body: t('volume.recreateBody'),
    action: t('volume.recreate'),
  })
  if (confirmed) recreate.mutate(volume)
}
// Archiving moves a volume to the object store; restoring opens RestoreVolumeDialog.
const archives = computed(() => !!meta.value?.storage.archives)
const archive = useAction(
  ({ volume, to }: { volume: Volume; to: 'archive' | 'cancel' }) =>
    unwrap(
      api.POST(
        to === 'archive'
          ? '/v1/volumes/{volume_id}/archive'
          : '/v1/volumes/{volume_id}/archive/cancel',
        { params: { path: { volume_id: volume.id } } },
      ),
    ),
  {
    invalidate: ['volumes', 'teams'],
    success: ({ volume, to }) =>
      t(`volume.archives.${{ archive: 'archived', cancel: 'kept' }[to]}`, {
        name: volume.name,
      }),
  },
)
async function confirmArchive(volume: Volume) {
  if (
    await confirm({
      title: t('volume.archives.archiveTitle', { name: volume.name }),
      body: t('volume.archives.archiveBody'),
      action: t('volume.archives.archive'),
    })
  )
    archive.mutate({ volume, to: 'archive' })
}
// Many at once, each as alone; those it could not do stay selected.
const selected = ref<string[]>([])
watch([view, teamId, everyone], () => {
  selected.value = []
})
const selectedVolumes = computed(() =>
  selected.value
    .map((id) => data.value?.items.find((volume) => volume.id === id))
    .filter((volume): volume is Volume => !!volume),
)
const nameOf = (id: string) => data.value?.items.find((volume) => volume.id === id)?.name ?? id
const batch = useAction(
  async (action: 'delete' | 'archive') => {
    const result = await unwrap(
      api.POST('/v1/volumes/batch', { body: { ids: selected.value, action } }),
    )
    reportBatch(result, `volume.${action}`, nameOf)
    selected.value = Object.keys(result.failed)
  },
  { invalidate: ['volumes', 'teams'] },
)
async function confirmBatch(action: 'delete' | 'archive') {
  const n = selected.value.length
  const confirmed = await confirm(
    action === 'delete'
      ? {
          title: t('volume.deleteManyTitle', n),
          body: `${selected.value.map(nameOf).join(', ')}\n\n${t('volume.deleteBody')}`,
          action: t('volume.delete'),
        }
      : {
          title: t('volume.archives.archiveManyTitle', n),
          body: `${selected.value.map(nameOf).join(', ')}\n\n${t('volume.archives.archiveBody')}`,
          action: t('volume.archives.archive'),
        },
  )
  if (confirmed) batch.mutate(action)
}
function openRestore(volume: Volume) {
  restoringBatch.value = false
  restoring.value = [volume]
}
function openBatchRestore() {
  if (!selectedVolumes.value.length) return
  restoringBatch.value = true
  restoring.value = selectedVolumes.value
}
function onRestored(failed: string[]) {
  if (restoringBatch.value) selected.value = failed
}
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
    v-model:selected="selected"
    :columns
    :rows="data?.items"
    :row-key="(volume) => volume.id"
    :row-label="(volume) => volume.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!q"
    :selectable="!sharedView"
    :can-select="(volume) => volume.phase !== 'deleting' && canMaintain(volume)"
    @retry="refetch()"
    @reset="q = ''"
  >
    <template #selection>
      <template v-if="archives">
        <Button
          v-if="!archivedView"
          variant="outline"
          size="sm"
          :disabled="batch.isPending.value"
          @click="confirmBatch('archive')"
        >
          <Archive />{{ t('volume.archives.archive') }}
        </Button>
        <Button
          v-else
          variant="outline"
          size="sm"
          :disabled="batch.isPending.value || !selectedVolumes.length"
          @click="openBatchRestore"
        >
          <ArchiveRestore />{{ t('volume.archives.restore') }}
        </Button>
      </template>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="confirmBatch('delete')"
      >
        <Trash2 />{{ t('common.delete') }}
      </Button>
    </template>
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('volume.search')" />
      <Segmented
        :model-value="
          everyone
            ? archivedView
              ? 'archived'
              : ''
            : archivedView
              ? 'archived'
              : sharedView
                ? 'shared'
                : ''
        "
        :label="t('volume.share.view')"
        :options="
          everyone
            ? [
                { value: '', label: t('volume.share.active') },
                { value: 'archived', label: t('volume.share.archived') },
              ]
            : [
                { value: '', label: t('volume.share.own') },
                { value: 'shared', label: t('volume.share.withTeam') },
                { value: 'archived', label: t('volume.share.archived') },
              ]
        "
        @update:model-value="(value) => (view = value)"
      />
      <Button :as="RouterLink" :to="{ name: 'volume-new' }" class="ml-auto">
        <Plus />{{ t('volume.create') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <span class="flex flex-wrap items-center gap-2 font-medium">
        {{ row.name }}
        <Badge v-if="row.auto_delete" variant="muted">{{ t('volume.home') }}</Badge>
        <Badge v-if="row.shared" variant="muted">{{ t('volume.shared') }}</Badge>
        <Badge v-if="rowShareAccess(row)" variant="muted">{{
          shareLabel(rowShareAccess(row)!)
        }}</Badge>
      </span>
    </template>
    <template #cell-team="{ row }">
      {{ row.personal ? t('team.personalOf', { name: row.team_name }) : row.team_name }}
    </template>
    <template #cell-size="{ row }">
      <span class="whitespace-nowrap tabular-nums">{{ size(row.size_mb, locale) }}</span>
      <span v-if="row.archived_mb" class="text-muted-foreground block text-xs">{{
        t('volume.archives.holds', { size: size(row.archived_mb, locale) })
      }}</span>
      <span v-if="placement(row)" class="text-muted-foreground block text-xs">{{
        placement(row)
      }}</span>
    </template>
    <template #cell-used="{ row }">
      <span class="text-muted-foreground whitespace-nowrap">{{
        relativeTime(row.last_used_at, locale)
      }}</span>
    </template>
    <template #cell-attachment="{ row }">
      <template v-if="row.mounts.length">
        <RouterLink
          :to="{ name: 'workspaces', query: { ws: row.mounts[0]!.workspace_id } }"
          class="hover:text-primary font-medium hover:underline"
        >
          {{ row.mounts[0]!.workspace_name }}
        </RouterLink>
        <span v-if="row.mounts.length > 1" class="text-muted-foreground">
          +{{ row.mounts.length - 1 }}</span
        >
        <p class="text-muted-foreground font-mono text-xs">{{ row.mounts[0]!.mount_path }}</p>
      </template>
      <span v-else class="text-muted-foreground">{{ t('volume.detachedState') }}</span>
    </template>
    <template #cell-phase="{ row }">
      <PhaseBadge :phase="row.phase" />
      <StatusNote :resource="row" />
    </template>
    <template #actions="{ row }">
      <template v-if="row.phase !== 'deleting'">
        <IconButton
          v-if="canManage(row) && row.phase === 'lost'"
          :label="t('volume.recreate')"
          @click="confirmRecreate(row)"
        >
          <RotateCcw />
        </IconButton>
        <IconButton
          v-if="row.phase === 'ready' && canClone(row)"
          :label="t('volume.clone.action')"
          @click="cloning = row"
        >
          <Copy />
        </IconButton>
        <template v-if="canMaintain(row)">
          <IconButton
            v-if="archives && row.phase === 'ready' && !row.archive"
            :label="t('volume.archives.archive')"
            @click="confirmArchive(row)"
          >
            <Archive />
          </IconButton>
          <IconButton
            v-if="row.archive === 'archived'"
            :label="t('volume.archives.restore')"
            @click="openRestore(row)"
          >
            <ArchiveRestore />
          </IconButton>
          <IconButton
            v-if="row.archive === 'out'"
            :label="t('volume.archives.cancel')"
            @click="archive.mutate({ volume: row, to: 'cancel' })"
          >
            <Ban />
          </IconButton>
          <IconButton
            v-if="canManage(row)"
            :as="RouterLink"
            :to="{ name: 'volume-edit', params: { id: row.id } }"
            :label="t('common.edit')"
          >
            <Pencil />
          </IconButton>
          <IconButton
            :label="t('common.delete')"
            :blocked="
              row.mounts.length
                ? t('volume.deleteBlocked', { workspace: row.mounts[0]!.workspace_name })
                : undefined
            "
            @click="confirmRemove(row)"
          >
            <Trash2 />
          </IconButton>
        </template>
      </template>
    </template>
    <template #empty>
      <State
        :icon="HardDrive"
        :title="
          t(
            archivedView
              ? 'volume.share.emptyArchivedTitle'
              : sharedView
                ? 'volume.share.emptySharedTitle'
                : 'volume.emptyTitle',
          )
        "
        :body="
          t(
            archivedView
              ? 'volume.share.emptyArchivedBody'
              : sharedView
                ? 'volume.share.emptySharedBody'
                : 'volume.emptyBody',
          )
        "
      />
    </template>
  </DataTable>
  <CloneDialog v-model="cloning" />
  <RestoreVolumeDialog v-model="restoring" :batch="restoringBatch" @restored="onRestored" />
</template>
