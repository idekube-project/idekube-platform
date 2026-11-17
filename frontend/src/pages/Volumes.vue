<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { HardDrive, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { usageQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import DataTable from '@/components/ui/DataTable.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import IconButton from '@/components/ui/IconButton.vue'
import Input from '@/components/ui/Input.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useFilter, usePaging } from '@/composables/urlState'
import { size } from '@/lib/format'

type Volume = Schemas['VolumeOut']

const { t, locale } = useI18n()
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()

const { data, error, refetch } = useQuery({
  queryKey: ['volumes', q, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/volumes', {
        params: { query: { q: q.value || undefined, limit: pageSize, offset: offset.value } },
      }),
    ),
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some((volume) => volume.phase === 'deleting') ? 3_000 : 15_000,
})
const { data: workspaceNames } = useQuery({
  queryKey: ['workspaces', 'names'],
  queryFn: () => unwrap(api.GET('/v1/workspaces', { params: { query: { limit: 200 } } })),
  select: (list) => new Map(list.items.map((workspace) => [workspace.id, workspace.name])),
})
const { data: usage } = useQuery(usageQuery)

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'size', label: t('volume.size') },
  { key: 'attachment', label: t('volume.attachedTo') },
  { key: 'phase', label: t('common.status'), class: 'hidden sm:table-cell' },
])
const workspaceName = (volume: Volume) =>
  workspaceNames.value?.get(volume.workspace_id ?? '') ?? volume.workspace_id

const editing = ref<Volume>()
const formOpen = ref(false)
const form = reactive({ name: '', size: {} as ResourceValues })
function edit(volume?: Volume) {
  editing.value = volume
  form.name = volume?.name ?? ''
  form.size = { storage_mb: volume?.size_mb ?? 10240 }
  formOpen.value = true
}
const limits = computed(() => {
  if (!usage.value) return undefined
  const free = usage.value.quota.storage_mb - usage.value.used.storage_mb
  return { storage_mb: free + (editing.value?.size_mb ?? 0) }
})

const invalidate = ['volumes', 'usage']
const save = useAction(
  () => {
    const body = { name: form.name, size_mb: form.size.storage_mb! }
    return editing.value
      ? unwrap(
          api.PATCH('/v1/volumes/{volume_id}', {
            params: { path: { volume_id: editing.value.id } },
            body,
          }),
        )
      : unwrap(api.POST('/v1/volumes', { body: { ...body, storage_class: '' } }))
  },
  {
    invalidate,
    success: () => t(editing.value ? 'volume.saved' : 'volume.created', { name: form.name }),
    done: () => (formOpen.value = false),
  },
)
const remove = useAction(
  (volume: Volume) =>
    unwrap(api.DELETE('/v1/volumes/{volume_id}', { params: { path: { volume_id: volume.id } } })),
  { invalidate, success: ({ name }) => t('volume.deleted', { name }) },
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
      <Button variant="primary" class="ml-auto" @click="edit()">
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
      <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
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
    <template #empty>
      <State :icon="HardDrive" :title="t('volume.emptyTitle')" :body="t('volume.emptyBody')" />
    </template>
  </DataTable>

  <FormDialog
    v-model:open="formOpen"
    :title="editing ? t('volume.editTitle', { name: editing.name }) : t('volume.create')"
    :description="editing ? t('volume.growOnly') : undefined"
    :action="editing ? t('common.save') : t('volume.create')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <Field :label="t('common.name')">
      <Input v-model="form.name" required maxlength="64" autocomplete="off" />
    </Field>
    <ResourceFields
      v-model="form.size"
      :keys="['storage_mb']"
      :max="limits"
      :min="{ storage_mb: editing?.size_mb ?? 128 }"
    />
  </FormDialog>
</template>
