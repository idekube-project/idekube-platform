<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { LayoutTemplate, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import TemplateForm from '@/components/TemplateForm.vue'
import Button from '@/components/ui/Button.vue'
import DataTable from '@/components/ui/DataTable.vue'
import IconButton from '@/components/ui/IconButton.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import State from '@/components/ui/State.vue'
import Switch from '@/components/ui/Switch.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useFilter, usePaging } from '@/composables/urlState'
import { cores, size } from '@/lib/format'

type Template = Schemas['TemplateOut']

const { t, locale } = useI18n()
const { can } = useMe()
const writable = computed(() => can('template:write'))
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()

const { data, error, refetch } = useQuery({
  queryKey: ['templates', q, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/templates', {
        params: { query: { q: q.value || undefined, limit: pageSize, offset: offset.value } },
      }),
    ),
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'image', label: t('workspace.image'), class: 'hidden md:table-cell' },
  { key: 'defaults', label: t('template.defaults'), class: 'hidden sm:table-cell' },
  ...(writable.value ? [{ key: 'enabled', label: t('template.enabled') }] : []),
])
const defaults = ({ resolved: { resources } }: Template) =>
  [
    `${cores(resources?.cpu_m ?? 0, locale.value)} vCPU`,
    size(resources?.memory_mb ?? 0, locale.value),
    resources?.gpu ? `${resources.gpu} GPU` : '',
    t('template.disk', { size: size(resources?.storage_mb ?? 0, locale.value) }),
  ]
    .filter(Boolean)
    .join(' · ')

const editing = ref<Template>()
const formOpen = ref(false)
function edit(template?: Template) {
  editing.value = template
  formOpen.value = true
}

const byId = (template: Template) => ({ params: { path: { template_id: template.id } } })
const setEnabled = useAction(
  ({ template, enabled }: { template: Template; enabled: boolean }) =>
    unwrap(api.PATCH('/v1/templates/{template_id}', { ...byId(template), body: { enabled } })),
  {
    invalidate: ['templates'],
    success: ({ template: { name }, enabled }) =>
      t(enabled ? 'template.enabledToast' : 'template.disabledToast', { name }),
  },
)
const remove = useAction(
  (template: Template) => unwrap(api.DELETE('/v1/templates/{template_id}', byId(template))),
  { invalidate: ['templates'], success: ({ name }) => t('template.deleted', { name }) },
)
async function confirmRemove(template: Template) {
  const confirmed = await confirm({
    title: t('template.deleteTitle', { name: template.name }),
    body: t('template.deleteBody'),
    action: t('template.delete'),
  })
  if (confirmed) remove.mutate(template)
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(template) => template.id"
    :row-label="(template) => template.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!q"
    @retry="refetch()"
    @reset="q = ''"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('template.search')" />
      <Button v-if="writable" variant="primary" class="ml-auto" @click="edit()">
        <Plus />{{ t('template.create') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">{{ row.name }}</p>
      <p v-if="row.description" class="text-muted">{{ row.description }}</p>
    </template>
    <template #cell-image="{ row }">
      <span class="text-muted font-mono text-xs break-all">{{ row.resolved.image }}</span>
    </template>
    <template #cell-defaults="{ row }">
      <span class="text-muted whitespace-nowrap tabular-nums">{{ defaults(row) }}</span>
    </template>
    <template #cell-enabled="{ row }">
      <Switch
        :model-value="row.enabled"
        :aria-label="t('template.enabledFor', { name: row.name })"
        @update:model-value="(enabled) => setEnabled.mutate({ template: row, enabled })"
      />
    </template>
    <template v-if="writable" #actions="{ row }">
      <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
      <IconButton :label="t('common.delete')" @click="confirmRemove(row)"><Trash2 /></IconButton>
    </template>
    <template #empty>
      <State
        :icon="LayoutTemplate"
        :title="t('template.emptyTitle')"
        :body="t(writable ? 'template.emptyBodyAdmin' : 'template.emptyBody')"
      />
    </template>
  </DataTable>

  <TemplateForm v-model:open="formOpen" :template="editing" />
</template>
