<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { GraduationCap, Link2, Pencil, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import Modal from '@/components/common/Modal.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { dateTime } from '@/lib/format'

type Platform = Schemas['PlatformOut']

const { t, locale } = useI18n()
// Where the LMS sends teachers back, as this console is reached.
const console = window.location.origin
const page = ref(1)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/canvas/platforms'),
})
const columns = computed(() => [
  { key: 'title', label: t('modules.canvas.platform') },
  { key: 'files', label: t('modules.canvas.files'), class: 'hidden md:table-cell' },
  { key: 'created', label: t('modules.canvas.registered'), class: 'hidden lg:table-cell' },
])

const linking = ref(false)
const link = useAction(() => unwrap(api.POST('/v1/canvas/registrations')), { invalidate: [] })
const made = computed(() => link.data.value)
function makeLink() {
  link.mutate(undefined, { onSuccess: () => (linking.value = true) })
}

const editing = reactive({
  open: false,
  id: '',
  title: '',
  api_client_id: '',
  api_client_secret: '',
  auto_create: true,
  quota: {} as Record<string, number | null>,
})
function edit(p: Platform) {
  Object.assign(editing, {
    open: true,
    id: p.id,
    title: p.title,
    api_client_id: p.api_client_id,
    api_client_secret: p.api_client_id ? '**********' : '',
    auto_create: p.auto_create,
    quota: { ...p.learner_quota },
  })
}
const save = useAction(
  () =>
    unwrap(
      api.PUT('/v1/canvas/platforms/{platform_id}', {
        params: { path: { platform_id: editing.id } },
        body: {
          title: editing.title,
          api_client_id: editing.api_client_id,
          api_client_secret: editing.api_client_secret,
          auto_create: editing.auto_create,
          learner_quota: {
            workspaces: editing.quota.workspaces ?? 0,
            cpu_m: editing.quota.cpu_m ?? 0,
            memory_mb: editing.quota.memory_mb ?? 0,
            storage_mb: editing.quota.storage_mb ?? 0,
            gpu: 0,
            archive_mb: editing.quota.archive_mb ?? 0,
            bandwidth_mbps: editing.quota.bandwidth_mbps ?? 0,
            accelerators: {},
          },
        },
      }),
    ),
  {
    invalidate: ['canvas'],
    success: () => t('modules.canvas.saved'),
    done: () => (editing.open = false),
  },
)
const remove = useAction(
  (p: Platform) =>
    unwrap(
      api.DELETE('/v1/canvas/platforms/{platform_id}', { params: { path: { platform_id: p.id } } }),
    ),
  { invalidate: ['canvas'], success: ({ title }) => t('modules.canvas.removed', { title }) },
)
async function confirmRemove(p: Platform) {
  if (
    await confirm({
      title: t('modules.canvas.removeTitle', { title: p.title }),
      body: t('modules.canvas.removeBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(p)
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data"
    :row-key="(p) => p.id"
    :row-label="(p) => p.title"
    :total="data?.length ?? 0"
    :page-size="50"
    :error
    @retry="refetch()"
  >
    <template #toolbar>
      <Button class="ml-auto" :loading="link.isPending.value" @click="makeLink">
        <Link2 />{{ t('modules.canvas.register') }}
      </Button>
    </template>
    <template #cell-title="{ row }">
      <p class="font-medium">{{ row.title }}</p>
      <p class="text-muted-foreground font-mono text-xs">
        {{ row.base_url }} · {{ row.client_id }}
      </p>
    </template>
    <template #cell-files="{ row }">
      {{ row.api_client_id ? t('modules.canvas.filesOn') : t('modules.canvas.filesOff') }}
    </template>
    <template #cell-created="{ row }">
      <span class="text-muted-foreground">{{ dateTime(row.created_at, locale) }}</span>
    </template>
    <template #actions="{ row }">
      <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
      <IconButton :label="t('common.delete')" @click="confirmRemove(row)"><Trash2 /></IconButton>
    </template>
    <template #empty>
      <State
        :icon="GraduationCap"
        :title="t('modules.canvas.none')"
        :body="t('modules.canvas.noneBody')"
      />
    </template>
  </DataTable>

  <Modal v-model:open="linking" :title="t('modules.canvas.register')">
    <div v-if="made" class="space-y-4">
      <p class="text-muted-foreground">{{ t('modules.canvas.registerHint') }}</p>
      <CopyBlock :text="made.url" />
      <p class="text-muted-foreground text-xs">{{ t('modules.canvas.byHand') }}</p>
      <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs">
        <dt class="text-muted-foreground">{{ t('modules.canvas.loginURL') }}</dt>
        <dd class="font-mono break-all">{{ made.login }}</dd>
        <dt class="text-muted-foreground">{{ t('modules.canvas.launchURL') }}</dt>
        <dd class="font-mono break-all">{{ made.launch }}</dd>
        <dt class="text-muted-foreground">{{ t('modules.canvas.jwksURL') }}</dt>
        <dd class="font-mono break-all">{{ made.jwks }}</dd>
      </dl>
    </div>
  </Modal>

  <FormDialog
    v-model:open="editing.open"
    :title="t('modules.canvas.edit')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <FormField :label="t('modules.canvas.platform')">
      <Input v-model="editing.title" required maxlength="128" />
    </FormField>
    <FormField
      :label="t('modules.canvas.apiClientID')"
      :hint="t('modules.canvas.apiHint', { console })"
    >
      <Input v-model="editing.api_client_id" maxlength="255" autocomplete="off" />
    </FormField>
    <FormField :label="t('modules.canvas.apiClientSecret')">
      <Input v-model="editing.api_client_secret" type="password" autocomplete="off" />
    </FormField>
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('modules.canvas.autoCreate') }}</span>
      <Switch v-model="editing.auto_create" />
    </label>
    <section class="space-y-2">
      <h3 class="text-[13px] font-medium">{{ t('modules.canvas.learnerQuota') }}</h3>
      <p class="text-muted-foreground text-xs">{{ t('modules.canvas.learnerQuotaHint') }}</p>
      <ResourceFields
        v-model="editing.quota"
        :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb']"
      />
    </section>
  </FormDialog>
</template>
