<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Plus, Server, Terminal } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { apiQuery } from '@/api/query'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useMe } from '@/composables/me'
import { useFilter } from '@/composables/urlState'
import { size } from '@/lib/format'
import { withWorkerCapacity, workerStatus } from '@/lib/workers'

const { t, locale } = useI18n()
const router = useRouter()
const { can } = useMe()

const q = useFilter('q')
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/workers', () => ({ params: { query: { q: q.value || undefined } } })),
  select: (workers) => workers.map(withWorkerCapacity),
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
      <Button
        v-if="can('worker:manage')"
        :as="RouterLink"
        :to="{ name: 'worker-new' }"
        class="ml-auto"
      >
        <Plus aria-hidden="true" />{{ t('worker.enroll') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">{{ row.title || row.name }}</p>
      <p class="text-muted-foreground font-mono text-xs">{{ row.name }}</p>
    </template>
    <template #cell-status="{ row }">
      <div class="flex flex-wrap items-center gap-1.5">
        <Badge v-if="!row.seen_at" variant="warning">{{ t('worker.neverConnected') }}</Badge>
        <Badge v-else :variant="workerStatus(row).tone">
          {{ t(`worker.${workerStatus(row).key}`) }}
        </Badge>
        <Button
          v-if="!row.seen_at && can('worker:manage')"
          variant="link"
          size="xs"
          class="h-auto p-0 text-xs"
          :as="RouterLink"
          :to="{ name: 'worker-install', params: { id: row.id } }"
          @click.stop
        >
          {{ t('worker.finishSetup') }}
        </Button>
      </div>
    </template>
    <template #cell-domain="{ row }">
      <span class="text-muted-foreground font-mono text-xs">
        {{ row.domain || row.install_config?.workspace_domain || t('worker.noDomain') }}
      </span>
    </template>
    <template #cell-workspaces="{ row }">
      <span class="text-muted-foreground tabular-nums">
        {{ t('worker.runningOf', { running: row.running, total: row.workspaces }) }}
      </span>
    </template>
    <template #cell-capacity="{ row }">
      <span
        v-if="row.capacity.cpu_m || row.capacity.memory_mb || row.capacity.storage_mb"
        class="text-muted-foreground inline-flex flex-wrap items-center gap-1.5 tabular-nums"
      >
        <span>
          {{
            [
              row.capacity.cpu_m
                ? t('worker.cores', { n: Number((row.capacity.cpu_m / 1000).toFixed(1)) })
                : '',
              row.capacity.memory_mb ? size(row.capacity.memory_mb, locale) : '',
              row.capacity.storage_mb ? size(row.capacity.storage_mb, locale) : '',
            ]
              .filter(Boolean)
              .join(' · ')
          }}
        </span>
        <Badge v-if="row.capacity.capped" variant="secondary">{{ t('worker.capped') }}</Badge>
      </span>
      <span v-else class="text-muted-foreground">—</span>
    </template>
    <template #cell-version="{ row }">
      <span class="text-muted-foreground font-mono text-xs">{{ row.agent_version || '—' }}</span>
    </template>
    <template v-if="can('worker:manage')" #actions="{ row }">
      <IconButton
        :label="t('worker.openInstall')"
        @click="router.push({ name: 'worker-install', params: { id: row.id } })"
      >
        <Terminal aria-hidden="true" />
      </IconButton>
    </template>
    <template #empty>
      <State :icon="Server" :title="t('worker.emptyTitle')" :body="t('worker.enrollHint')">
        <Button v-if="can('worker:manage')" :as="RouterLink" :to="{ name: 'worker-new' }">
          <Plus aria-hidden="true" />{{ t('worker.enroll') }}
        </Button>
      </State>
    </template>
  </DataTable>
</template>
