<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { DatabaseBackup, Download, Play } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { usePaging } from '@/composables/urlState'
import { bytes, dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const { page, pageSize, offset } = usePaging(20)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/backups', () => ({
    params: { query: { limit: pageSize, offset: offset.value } },
  })),
  placeholderData: keepPreviousData,
  // Follow one that is being taken.
  refetchInterval: (query) =>
    query.state.data?.items.some((r) => r.status === 'running') ? 5000 : false,
})
const columns = computed(() => [
  { key: 'when', label: t('modules.backup.when') },
  { key: 'size', label: t('modules.backup.size'), class: 'hidden sm:table-cell' },
  { key: 'status', label: t('common.status') },
])
const tones = { running: 'info', done: 'soft', failed: 'danger', pruned: 'muted' } as const

const take = useAction(() => unwrap(api.POST('/v1/backups')), {
  invalidate: ['backups', 'jobs'],
  success: () => t('modules.backup.taking'),
})
const download = useAction(
  (id: number) =>
    unwrap(api.GET('/v1/backups/{backup_id}/download', { params: { path: { backup_id: id } } })),
  { invalidate: [] },
)
function fetch(id: number) {
  download.mutate(id, { onSuccess: ({ url }) => window.location.assign(url) })
}
</script>

<template>
  <div class="space-y-4">
    <DataTable
      v-model:page="page"
      :columns
      :rows="data?.items"
      :row-key="(r) => String(r.id)"
      :row-label="(r) => r.name || String(r.id)"
      :total="data?.total ?? 0"
      :page-size
      :error
      @retry="refetch()"
    >
      <template #toolbar>
        <p class="text-muted-foreground">{{ t('modules.backup.hint') }}</p>
        <Button class="ml-auto" :loading="take.isPending.value" @click="take.mutate()">
          <Play />{{ t('modules.backup.now') }}
        </Button>
      </template>
      <template #cell-when="{ row }">
        <p class="font-medium">{{ dateTime(row.started_at, locale) }}</p>
        <p class="text-muted-foreground font-mono text-xs">{{ row.name }}</p>
        <p v-if="row.error" class="text-destructive text-xs">{{ row.error }}</p>
      </template>
      <template #cell-size="{ row }">
        <span class="tabular-nums">{{ row.bytes ? bytes(row.bytes, locale) : '—' }}</span>
        <span v-if="row.tables" class="text-muted-foreground block text-xs">{{
          t('modules.backup.tables', { n: row.tables })
        }}</span>
      </template>
      <template #cell-status="{ row }">
        <Badge :variant="tones[row.status]">{{ t(`modules.backup.status.${row.status}`) }}</Badge>
        <span class="text-muted-foreground ml-2 text-xs">{{ row.actor_name }}</span>
      </template>
      <template #actions="{ row }">
        <IconButton
          v-if="row.status === 'done'"
          :label="t('modules.backup.download')"
          @click="fetch(row.id)"
        >
          <Download />
        </IconButton>
      </template>
      <template #empty>
        <State
          :icon="DatabaseBackup"
          :title="t('modules.backup.none')"
          :body="t('modules.backup.noneBody')"
        />
      </template>
    </DataTable>

    <section class="border-border bg-card space-y-3 rounded-xl border p-5">
      <h2 class="text-base font-semibold">{{ t('modules.backup.restoreTitle') }}</h2>
      <p class="text-muted-foreground">{{ t('modules.backup.restoreHint') }}</p>
      <CopyBlock text="idekube restore backups/<name>.idekube.zst" />
    </section>
  </div>
</template>
