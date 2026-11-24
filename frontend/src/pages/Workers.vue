<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Plus, Server } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import WorkerInstall from '@/components/WorkerInstall.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import { Input } from '@/components/ui/input'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { rules } from '@/lib/rules'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import SearchInput from '@/components/common/SearchInput.vue'
import { useMe } from '@/composables/me'
import { useFilter } from '@/composables/urlState'
import { size } from '@/lib/format'
import { workerStatus } from '@/lib/workers'

const { t, locale } = useI18n()
const router = useRouter()
const { can } = useMe()

const q = useFilter('q')
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/workers', () => ({ params: { query: { q: q.value || undefined } } })),
  placeholderData: keepPreviousData,
  refetchInterval: 15_000,
})

const columns = computed(() => [
  { key: 'name', label: t('worker.name') },
  { key: 'status', label: t('worker.status') },
  { key: 'domain', label: t('worker.domain'), class: 'hidden md:table-cell' },
  { key: 'workspaces', label: t('worker.workspaces'), class: 'hidden sm:table-cell' },
  { key: 'capacity', label: t('worker.capacity'), class: 'hidden lg:table-cell' },
  { key: 'version', label: t('worker.version'), class: 'hidden lg:table-cell' },
])

const page = ref(1)
const enrolling = ref(false)
const draft = ref({ name: '', title: '' })
const installing = ref(false)
const enrolled = ref({ id: '', name: '', token: '' })
const enroll = useAction(() => unwrap(api.POST('/v1/workers', { body: draft.value })), {
  invalidate: ['workers'],
  success: () => t('worker.created'),
})
function submit() {
  enroll.mutate(undefined, {
    onSuccess: (created) => {
      enrolling.value = false
      enrolled.value = { id: created.worker.id, name: created.worker.name, token: created.token }
      installing.value = true
      draft.value = { name: '', title: '' }
    },
  })
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data"
    :row-key="(worker) => worker.id"
    :row-label="(worker) => worker.title || worker.name"
    :total="data?.length ?? 0"
    :page-size="500"
    :error
    :filtered="!!q"
    clickable
    @open="(worker) => router.push({ name: 'worker', params: { id: worker.id } })"
    @retry="refetch()"
    @reset="q = ''"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('worker.search')" />
      <p class="text-muted-foreground hidden flex-1 lg:block">{{ t('worker.enrollHint') }}</p>
      <Button v-if="can('worker:manage')" class="ml-auto" @click="enrolling = true">
        <Plus aria-hidden="true" />{{ t('worker.enroll') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">{{ row.title || row.name }}</p>
      <p class="text-muted-foreground font-mono text-xs">{{ row.name }}</p>
    </template>
    <template #cell-status="{ row }">
      <Badge :variant="workerStatus(row).tone">{{ t(`worker.${workerStatus(row).key}`) }}</Badge>
    </template>
    <template #cell-domain="{ row }">
      <span class="text-muted-foreground font-mono text-xs">{{
        row.domain || t('worker.noDomain')
      }}</span>
    </template>
    <template #cell-workspaces="{ row }">
      <span class="text-muted-foreground tabular-nums">
        {{ t('worker.runningOf', { running: row.running, total: row.workspaces }) }}
      </span>
    </template>
    <template #cell-capacity="{ row }">
      <span v-if="row.inventory.cpu_m" class="text-muted-foreground tabular-nums">
        {{ t('worker.cores', { n: Math.round(row.inventory.cpu_m / 1000) }) }} ·
        {{ size(row.inventory.memory_mb, locale) }}
      </span>
      <span v-else class="text-muted-foreground">—</span>
    </template>
    <template #cell-version="{ row }">
      <span class="text-muted-foreground font-mono text-xs">{{ row.agent_version || '—' }}</span>
    </template>
    <template #empty>
      <State :icon="Server" :title="t('worker.emptyTitle')" :body="t('worker.enrollHint')" />
    </template>
  </DataTable>

  <FormDialog
    v-model:open="enrolling"
    :title="t('worker.enroll')"
    :description="t('worker.enrollHint')"
    :action="t('worker.enroll')"
    :loading="enroll.isPending.value"
    @submit="submit"
  >
    <FormField :label="t('worker.name')">
      <CheckedInput v-model="draft.name" required :rule="rules.label" />
    </FormField>
    <FormField :label="t('worker.title')">
      <Input v-model="draft.title" maxlength="128" />
    </FormField>
  </FormDialog>
  <WorkerInstall
    v-model:open="installing"
    :name="enrolled.name"
    :token="enrolled.token"
    domain=""
    @done="router.push({ name: 'worker', params: { id: enrolled.id } })"
  />
</template>
