<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import {
  Archive,
  ArchiveRestore,
  Ban,
  Copy,
  HardDrive,
  Link2,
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
import { atLeast, useTeam, useTeamRoles } from '@/composables/team'
import { useFilter, usePaging } from '@/composables/urlState'
import { TRANSITIONAL } from '@/lib/phase'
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
const { current, everyone } = useTeam()
const { roleOf } = useTeamRoles()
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
    state.data?.items.some((volume) => TRANSITIONAL.has(volume.phase)) ? 3_000 : 15_000,
})
type VolumeDialog =
  | { kind: 'none' }
  | { kind: 'clone'; volumeId: string; fallback: Volume }
  | { kind: 'restore'; volumeIds: string[]; fallbacks: Map<string, Volume>; batch: boolean }

const dialog = ref<VolumeDialog>({ kind: 'none' })
const cloning = computed<Volume | undefined>({
  get: () => {
    const current = dialog.value
    if (current.kind !== 'clone') return undefined
    return data.value?.items.find((volume) => volume.id === current.volumeId) ?? current.fallback
  },
  set: (volume) => {
    dialog.value = volume
      ? { kind: 'clone', volumeId: volume.id, fallback: volume }
      : { kind: 'none' }
  },
})
const restoring = computed<Volume[]>({
  get: () => {
    const current = dialog.value
    if (current.kind !== 'restore') return []
    const live = new Map((data.value?.items ?? []).map((volume) => [volume.id, volume]))
    return current.volumeIds
      .map((id) => live.get(id) ?? current.fallbacks.get(id))
      .filter((volume): volume is Volume => !!volume)
  },
  set: (vols) => {
    if (!vols.length) {
      dialog.value = { kind: 'none' }
      return
    }
    const batch = dialog.value.kind === 'restore' ? dialog.value.batch : false
    dialog.value = {
      kind: 'restore',
      volumeIds: vols.map((v) => v.id),
      fallbacks: new Map(vols.map((v) => [v.id, v])),
      batch,
    }
  },
})
const restoringBatch = computed(() => dialog.value.kind === 'restore' && dialog.value.batch)

const accessCtx = (volume: Volume): AccessContext => ({
  userId: me.value?.id,
  teamRole: roleOf(volume.team_id),
  manageAll: can('storage:manage') || can('team:manage'),
})
const canManage = (volume: Volume) => isVolumeOwner(volume, accessCtx(volume))
const canMaintain = (volume: Volume) => canManage(volume) || can('storage:maintain')
const canClone = (volume: Volume) =>
  canManage(volume) || volume.shares.some(({ team_id }) => atLeast(roleOf(team_id), 'member'))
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
      t(
        to === 'archive'
          ? 'volume.archives.archived'
          : volume.archive === 'in'
            ? 'volume.archives.returning'
            : 'volume.archives.kept',
        { name: volume.name },
      ),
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
watch([view, teamId, everyone], ([nextView, nextTeam, nextAll], prev) => {
  selected.value = []
  if (nextAll && nextView === 'shared') view.value = ''
  if (prev && (prev[1] || prev[2]) && (nextTeam !== prev[1] || nextAll !== prev[2])) {
    page.value = 1
  }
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
  const allExternal =
    selectedVolumes.value.length > 0 && selectedVolumes.value.every((volume) => volume.external)
  const someExternal = selectedVolumes.value.some((volume) => volume.external)
  const deleteBody = allExternal
    ? t('volume.adopt.deleteBody')
    : someExternal
      ? t('volume.adopt.deleteMixedBody')
      : t('volume.deleteBody')
  const confirmed = await confirm(
    action === 'delete'
      ? {
          title: t('volume.deleteManyTitle', n),
          body: `${selected.value.map(nameOf).join(', ')}\n\n${deleteBody}`,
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
  dialog.value = {
    kind: 'restore',
    volumeIds: [volume.id],
    fallbacks: new Map([[volume.id, volume]]),
    batch: false,
  }
}
function openBatchRestore() {
  if (!selectedVolumes.value.length) return
  dialog.value = {
    kind: 'restore',
    volumeIds: selectedVolumes.value.map((volume) => volume.id),
    fallbacks: new Map(selectedVolumes.value.map((volume) => [volume.id, volume])),
    batch: true,
  }
}
function onRestored(failed: string[]) {
  if (dialog.value.kind === 'restore' && dialog.value.batch) selected.value = failed
}
async function confirmRemove(volume: Volume) {
  const confirmed = await confirm({
    title: t(volume.external ? 'volume.adopt.deleteTitle' : 'volume.deleteTitle', {
      name: volume.name,
    }),
    body: t(volume.external ? 'volume.adopt.deleteBody' : 'volume.deleteBody'),
    action: t(volume.external ? 'volume.adopt.delete' : 'volume.delete'),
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
          :disabled="
            batch.isPending.value ||
            (selectedVolumes.length > 0 && selectedVolumes.every((volume) => volume.external))
          "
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
      <div class="ml-auto flex items-center gap-2">
        <Button
          v-if="can('storage:manage')"
          :as="RouterLink"
          :to="{ name: 'volume-new', query: { mode: 'external' } }"
          variant="outline"
        >
          <Link2 />{{ t('volume.adopt.action') }}
        </Button>
        <Button :as="RouterLink" :to="{ name: 'volume-new' }">
          <Plus />{{ t('volume.create') }}
        </Button>
      </div>
    </template>
    <template #cell-name="{ row }">
      <span class="flex flex-wrap items-center gap-2 font-medium">
        {{ row.name }}
        <Badge v-if="row.external" variant="muted">{{ t('volume.external') }}</Badge>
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
      <span class="whitespace-nowrap tabular-nums">{{
        row.external && row.size_mb === 0
          ? row.capacity_mb
            ? size(row.capacity_mb, locale)
            : '—'
          : size(row.size_mb, locale)
      }}</span>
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
        <p v-if="row.mounts[0]!.sub_path" class="text-muted-foreground font-mono text-xs">
          {{ t('volume.subPathValue', { path: row.mounts[0]!.sub_path }) }}
        </p>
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
          v-if="canManage(row) && row.phase === 'lost' && !row.external"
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
            v-if="archives && row.phase === 'ready' && !row.archive && !row.external"
            :label="t('volume.archives.archive')"
            @click="confirmArchive(row)"
          >
            <Archive />
          </IconButton>
          <IconButton
            v-if="!row.external && row.archive === 'archived' && row.phase === 'archived'"
            :label="t('volume.archives.restore')"
            @click="openRestore(row)"
          >
            <ArchiveRestore />
          </IconButton>
          <IconButton
            v-if="row.archive === 'out' || (row.archive === 'in' && row.phase === 'failed')"
            :label="t(row.archive === 'in' ? 'volume.archives.rollback' : 'volume.archives.cancel')"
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
      >
        <div v-if="!archivedView && !sharedView" class="flex flex-wrap justify-center gap-2">
          <Button :as="RouterLink" :to="{ name: 'volume-new' }">
            <Plus />{{ t('volume.create') }}
          </Button>
          <Button
            v-if="can('storage:manage')"
            variant="outline"
            :as="RouterLink"
            :to="{ name: 'volume-new', query: { mode: 'external' } }"
          >
            <Link2 />{{ t('volume.adopt.action') }}
          </Button>
        </div>
      </State>
    </template>
  </DataTable>
  <CloneDialog v-model="cloning" />
  <RestoreVolumeDialog v-model="restoring" :batch="restoringBatch" @restored="onRestored" />
</template>
