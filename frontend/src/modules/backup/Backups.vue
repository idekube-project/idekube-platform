<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import {
  CalendarClock,
  Check,
  DatabaseBackup,
  Download,
  Play,
  Settings2,
  Terminal,
  TriangleAlert,
} from 'lucide-vue-next'
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { toast } from '@/composables/toast'
import { usePaging } from '@/composables/urlState'
import { copyText } from '@/lib/clipboard'
import { bytes, dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const { can } = useMe()
const { page, pageSize, offset } = usePaging(20)
const { data: meta } = useQuery(metaQuery)
const objectStorageUnset = computed(() => meta.value !== undefined && !meta.value.storage.archives)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/backups', () => ({
    params: { query: { limit: pageSize, offset: offset.value } },
  })),
  placeholderData: keepPreviousData,
  // Follow one that is being taken.
  refetchInterval: (query) =>
    query.state.data?.items.some((r) => r.status === 'running') ? 5000 : false,
})
const { data: preview } = useQuery({
  ...apiQuery('/v1/backups/schedule/preview', () => ({ params: { query: { count: 5 } } })),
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
    reauthenticated(() =>
      unwrap(api.GET('/v1/backups/{backup_id}/download', { params: { path: { backup_id: id } } })),
    ),
  { invalidate: [] },
)
function fetch(id: number) {
  download.mutate(id, { onSuccess: ({ url }) => window.location.assign(url) })
}

const restoreCommand = (name: string) => `idekube restore ${name}`
const latestDone = computed(() => data.value?.items.find((r) => r.status === 'done' && r.name))
const copiedId = ref<number | null>(null)
const announcement = ref('')
let copyTimer: ReturnType<typeof setTimeout> | undefined

async function copyRestore(id: number, name: string) {
  const ok = await copyText(restoreCommand(name))
  if (copyTimer) clearTimeout(copyTimer)
  if (ok) {
    copiedId.value = id
    announcement.value = t('modules.backup.restoreCopied')
    toast.success(t('modules.backup.restoreCopied'))
    copyTimer = setTimeout(() => {
      copiedId.value = null
      announcement.value = ''
    }, 2000)
  } else {
    copiedId.value = null
    announcement.value = t('common.copyFailed')
    toast.error(t('common.copyFailed'))
  }
}

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer)
})
</script>

<template>
  <div class="space-y-4">
    <section
      v-if="objectStorageUnset"
      class="border-warning/30 bg-warning/10 text-warning flex flex-wrap items-center justify-between gap-3 rounded-xl border p-4 text-sm"
      role="note"
    >
      <div class="flex min-w-0 flex-1 items-start gap-2.5">
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <p>{{ t('modules.backup.objectStorageUnset') }}</p>
      </div>
      <Button v-if="can('settings:read')" variant="outline" size="sm" as-child>
        <RouterLink to="/settings?section=object_storage">
          <Settings2 />{{ t('modules.backup.configureStorage') }}
        </RouterLink>
      </Button>
    </section>

    <section
      v-if="preview"
      class="border-border bg-card flex flex-wrap items-start justify-between gap-4 rounded-xl border p-5"
    >
      <div class="min-w-0 flex-1 space-y-2">
        <div class="flex flex-wrap items-center gap-2">
          <CalendarClock class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <h2 class="text-sm font-semibold">{{ t('modules.backup.scheduleTitle') }}</h2>
          <Badge :variant="preview.enabled ? 'soft' : 'muted'">
            {{
              preview.enabled
                ? t('modules.backup.scheduleActive', {
                    schedule: preview.schedule,
                    timezone: preview.timezone,
                  })
                : t('modules.backup.scheduleOff')
            }}
          </Badge>
        </div>
        <div v-if="preview.enabled && preview.next_runs.length" class="space-y-1">
          <p class="text-muted-foreground text-xs">{{ t('modules.backup.nextRuns') }}</p>
          <ul class="flex flex-wrap gap-1.5">
            <li v-for="run in preview.next_runs" :key="run">
              <Badge variant="muted" class="font-mono text-xs font-normal">
                {{ dateTime(run, locale) }}
              </Badge>
            </li>
          </ul>
        </div>
      </div>
      <Button v-if="can('settings:read')" variant="outline" size="sm" as-child>
        <RouterLink to="/settings?section=backup">
          <Settings2 />{{ t('modules.backup.configureSchedule') }}
        </RouterLink>
      </Button>
    </section>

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
        <Button
          class="ml-auto"
          :loading="take.isPending.value"
          :disabled="objectStorageUnset"
          @click="take.mutate()"
        >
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
          v-if="row.status === 'done' && row.name"
          :label="copiedId === row.id ? t('common.copied') : t('modules.backup.copyRestore')"
          @click="copyRestore(row.id, row.name)"
        >
          <Check v-if="copiedId === row.id" class="text-primary" />
          <Terminal v-else />
        </IconButton>
        <IconButton
          v-if="row.status === 'done'"
          :label="t('modules.backup.download')"
          :loading="download.isPending.value && download.variables.value === row.id"
          :disabled="download.isPending.value"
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
      <CopyBlock
        :text="
          latestDone
            ? restoreCommand(latestDone.name)
            : 'idekube restore backups/<name>.idekube.zst'
        "
      />
    </section>
    <span class="sr-only" aria-live="polite">{{ announcement }}</span>
  </div>
</template>
