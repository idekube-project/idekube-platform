<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Ban, ListChecks, Play, RotateCcw, X } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import Modal from '@/components/common/Modal.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import TabPanels from '@/components/common/TabPanels.vue'
import UnitInput from '@/components/settings/UnitInput.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import SearchInput from '@/components/common/SearchInput.vue'
import { useFilter, usePaging, useQueryParam } from '@/composables/urlState'
import { dateTime, duration, relativeTime } from '@/lib/format'

type Job = Schemas['JobOut']
type Kind = Schemas['KindOut']

const STATUSES = ['queued', 'running', 'succeeded', 'failed', 'cancelled'] as const
const tones = {
  queued: 'muted',
  running: 'info',
  succeeded: 'soft',
  failed: 'danger',
  cancelled: 'warning',
} as const

const { t, locale } = useI18n()
const { can } = useMe()
const manage = computed(() => can('job:manage'))
const tab = useQueryParam('tab')
const active = computed({ get: () => tab.value || 'runs', set: (value) => (tab.value = value) })
const status = useFilter('status')
const kind = useFilter('kind')
const q = useFilter('q')
const { page, pageSize, offset } = usePaging(50)

const jobs = useQuery({
  ...apiQuery('/v1/jobs', () => ({
    params: {
      query: {
        status: (status.value || undefined) as Job['status'] | undefined,
        kind: kind.value || undefined,
        q: q.value || undefined,
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  enabled: () => active.value === 'runs',
  placeholderData: keepPreviousData,
  refetchInterval: (state) =>
    active.value !== 'runs'
      ? false
      : state.state.data?.items.some((job) => job.status === 'queued' || job.status === 'running')
        ? 3_000
        : 15_000,
})
const kinds = useQuery({
  ...apiQuery('/v1/job-kinds'),
})

const columns = computed(() => [
  { key: 'kind', label: t('job.kind') },
  { key: 'status', label: t('common.status') },
  { key: 'attempts', label: t('job.attempts'), class: 'hidden md:table-cell' },
  { key: 'when', label: t('job.when'), class: 'hidden sm:table-cell' },
  { key: 'by', label: t('job.by'), class: 'hidden lg:table-cell' },
])
const kindColumns = computed(() => [
  { key: 'name', label: t('job.kind') },
  { key: 'interval', label: t('job.interval') },
  { key: 'next', label: t('job.nextRun'), class: 'hidden sm:table-cell' },
  ...(manage.value ? [{ key: 'enabled', label: t('job.enabled') }] : []),
])

const when = (job: Job) => job.finished_at ?? job.started_at ?? job.run_at
const took = (job: Job) =>
  job.started_at && job.finished_at
    ? duration(
        Math.max(1, (Date.parse(job.finished_at) - Date.parse(job.started_at)) / 1000),
        locale.value,
      )
    : ''

const selectedJob = ref<{ id: number; fallback: Job } | null>(null)
const shown = computed(() => {
  if (!selectedJob.value) return undefined
  return (
    jobs.data.value?.items.find((job) => job.id === selectedJob.value!.id) ??
    selectedJob.value.fallback
  )
})
function show(job: Job) {
  selectedJob.value = { id: job.id, fallback: job }
}
function closeDetail() {
  selectedJob.value = null
}
const json = (value: unknown) => JSON.stringify(value, null, 2)

const byId = (job: Job) => ({ params: { path: { job_id: job.id } } })
const invalidate: Resource[] = ['jobs', 'job-kinds']
const retry = useAction((job: Job) => unwrap(api.POST('/v1/jobs/{job_id}/retry', byId(job))), {
  invalidate,
  success: ({ kind }) => t('job.retried', { kind }),
  done: closeDetail,
})
const cancel = useAction((job: Job) => unwrap(api.POST('/v1/jobs/{job_id}/cancel', byId(job))), {
  invalidate,
  success: ({ kind }) => t('job.cancelled', { kind }),
  done: closeDetail,
})
async function confirmCancel(job: Job) {
  const confirmed = await confirm({
    title: t('job.cancelTitle', { kind: job.kind }),
    body: t('job.cancelBody'),
    action: t('job.cancel'),
  })
  if (confirmed) cancel.mutate(job)
}

const run = useAction(
  (name: string) =>
    unwrap(api.POST('/v1/job-kinds/{kind}/run', { params: { path: { kind: name } } })),
  { invalidate, success: (name) => t('job.started', { kind: name }) },
)
const tune = useAction(
  ({ name, body }: { name: string; body: Schemas['ScheduleUpdate'] }) =>
    unwrap(api.PATCH('/v1/job-kinds/{kind}', { params: { path: { kind: name } }, body })),
  { invalidate, success: ({ name }) => t('job.scheduleSaved', { kind: name }) },
)

const intervalDrafts = reactive<Record<string, number | null | undefined>>({})
const intervalValue = (row: Kind) =>
  row.name in intervalDrafts ? intervalDrafts[row.name] : row.schedule?.interval_s
const intervalDirty = (row: Kind) =>
  row.schedule != null &&
  row.name in intervalDrafts &&
  intervalDrafts[row.name] !== row.schedule.interval_s
const intervalValid = (row: Kind) => {
  const value = intervalValue(row)
  return typeof value === 'number' && Number.isFinite(value) && Math.round(value) >= 10
}
function saveInterval(row: Kind) {
  if (!intervalDirty(row) || !intervalValid(row)) return
  const seconds = Math.round(intervalValue(row)!)
  tune.mutate(
    { name: row.name, body: { interval_s: seconds } },
    { onSuccess: () => delete intervalDrafts[row.name] },
  )
}
function discardInterval(row: Kind) {
  delete intervalDrafts[row.name]
}

async function toggleSchedule(row: Kind, enabled: boolean) {
  if (!enabled) {
    const confirmed = await confirm({
      title: t('job.disableTitle', { kind: row.name }),
      body: t('job.disableBody'),
      action: t('job.disable'),
    })
    if (!confirmed) return
  }
  tune.mutate({ name: row.name, body: { enabled } })
}

function resetFilters() {
  status.value = ''
  kind.value = ''
  q.value = ''
}
</script>

<template>
  <TabPanels
    v-model="active"
    :label="t('nav.jobs')"
    :tabs="[
      { value: 'runs', label: t('job.runs') },
      { value: 'kinds', label: t('job.kinds') },
    ]"
  >
    <template #runs>
      <DataTable
        v-model:page="page"
        :columns
        :rows="jobs.data.value?.items"
        :row-key="(job) => String(job.id)"
        :row-label="(job) => job.kind"
        :total="jobs.data.value?.total ?? 0"
        :page-size
        :error="jobs.error.value"
        :filtered="!!(status || kind || q)"
        clickable
        @open="show"
        @retry="jobs.refetch()"
        @reset="resetFilters"
      >
        <template #toolbar>
          <SearchInput v-model="q" :placeholder="t('job.search')" />
          <div class="w-44">
            <OptionSelect
              v-model="status"
              :aria-label="t('common.status')"
              :options="[
                { value: '', label: t('job.anyStatus') },
                ...STATUSES.map((value) => ({ value, label: t(`job.status.${value}`) })),
              ]"
            />
          </div>
          <div class="w-56">
            <OptionSelect
              v-model="kind"
              :aria-label="t('job.kind')"
              :options="[
                { value: '', label: t('job.anyKind') },
                ...(kinds.data.value ?? []).map(({ name }) => ({ value: name, label: name })),
              ]"
            />
          </div>
        </template>
        <template #cell-kind="{ row }">
          <p class="font-mono text-xs font-medium">{{ row.kind }}</p>
          <p v-if="row.error" class="text-destructive line-clamp-1 text-xs">{{ row.error }}</p>
        </template>
        <template #cell-status="{ row }">
          <Badge :variant="tones[row.status]">{{ t(`job.status.${row.status}`) }}</Badge>
        </template>
        <template #cell-attempts="{ row }">
          <span class="text-muted-foreground tabular-nums"
            >{{ row.attempts }} / {{ row.max_attempts }}</span
          >
        </template>
        <template #cell-when="{ row }">
          <time
            :datetime="when(row)"
            :title="dateTime(when(row), locale)"
            class="text-muted-foreground"
          >
            {{ relativeTime(when(row), locale) }}
          </time>
          <span v-if="took(row)" class="text-muted-foreground"> · {{ took(row) }}</span>
        </template>
        <template #cell-by="{ row }">
          <span class="text-muted-foreground">{{ row.created_by_name }}</span>
        </template>
        <template v-if="manage" #actions="{ row }">
          <IconButton
            v-if="row.status === 'failed' || row.status === 'cancelled'"
            :label="t('job.retry')"
            @click.stop="retry.mutate(row)"
          >
            <RotateCcw />
          </IconButton>
          <IconButton
            v-if="row.status === 'queued' || row.status === 'running'"
            :label="t('job.cancel')"
            @click.stop="confirmCancel(row)"
          >
            <Ban />
          </IconButton>
        </template>
        <template #empty>
          <State :icon="ListChecks" :title="t('job.emptyTitle')" />
        </template>
      </DataTable>
    </template>

    <template #kinds>
      <DataTable
        :page="1"
        :columns="kindColumns"
        :rows="kinds.data.value"
        :row-key="(row) => row.name"
        :row-label="(row) => row.name"
        :total="kinds.data.value?.length ?? 0"
        :page-size="1000"
        :error="kinds.error.value"
        @retry="kinds.refetch()"
      >
        <template #cell-name="{ row }">
          <p class="font-mono text-xs font-medium">{{ row.name }}</p>
          <p class="text-muted-foreground text-xs">
            {{
              t('job.limits', {
                attempts: row.max_attempts,
                timeout: duration(row.timeout_s, locale),
              })
            }}
          </p>
        </template>
        <template #cell-interval="{ row }">
          <span v-if="!row.schedule" class="text-muted-foreground">{{ t('job.onDemand') }}</span>
          <div v-else-if="manage" class="space-y-1">
            <form class="flex items-center gap-1.5" @submit.prevent="saveInterval(row)">
              <div class="w-44">
                <UnitInput
                  :model-value="intervalValue(row)"
                  unit="seconds"
                  :minimum="10"
                  :of="t('job.intervalFor', { kind: row.name })"
                  :aria-label="t('job.intervalFor', { kind: row.name })"
                  @update:model-value="(value) => (intervalDrafts[row.name] = value)"
                />
              </div>
              <template v-if="intervalDirty(row)">
                <Button
                  type="submit"
                  size="xs"
                  variant="outline"
                  :disabled="!intervalValid(row)"
                  :loading="tune.isPending.value && tune.variables.value?.name === row.name"
                >
                  {{ t('common.save') }}
                </Button>
                <IconButton :label="t('settings.discard')" @click="discardInterval(row)">
                  <X />
                </IconButton>
              </template>
            </form>
            <p v-if="intervalDirty(row) && !intervalValid(row)" class="text-destructive text-xs">
              {{ t('job.intervalMin') }}
            </p>
          </div>
          <span v-else class="text-muted-foreground">{{
            duration(row.schedule.interval_s, locale)
          }}</span>
        </template>
        <template #cell-next="{ row }">
          <time
            v-if="row.schedule?.enabled"
            :datetime="row.schedule.next_run_at"
            class="text-muted-foreground"
          >
            {{ relativeTime(row.schedule.next_run_at, locale) }}
          </time>
          <span v-else class="text-muted-foreground">—</span>
        </template>
        <template #cell-enabled="{ row }">
          <Switch
            v-if="row.schedule"
            :model-value="row.schedule.enabled"
            :disabled="tune.isPending.value && tune.variables.value?.name === row.name"
            :aria-label="t('job.enabledFor', { kind: row.name })"
            @update:model-value="(enabled) => toggleSchedule(row, enabled)"
          />
        </template>
        <template v-if="manage" #actions="{ row }">
          <Button
            v-if="row.schedule || row.manual"
            variant="outline"
            size="sm"
            :loading="run.isPending.value && run.variables.value === row.name"
            @click="run.mutate(row.name)"
          >
            <Play />{{ t('job.runNow') }}
          </Button>
        </template>
      </DataTable>
    </template>
  </TabPanels>

  <Modal
    :open="!!shown"
    side="right"
    :title="shown?.kind ?? ''"
    @update:open="(open: boolean) => !open && closeDetail()"
  >
    <dl v-if="shown" class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-3 text-sm">
      <dt class="text-muted-foreground">{{ t('common.status') }}</dt>
      <dd>
        <Badge :variant="tones[shown.status]">{{ t(`job.status.${shown.status}`) }}</Badge>
      </dd>
      <dt class="text-muted-foreground">{{ t('job.attempts') }}</dt>
      <dd class="tabular-nums">{{ shown.attempts }} / {{ shown.max_attempts }}</dd>
      <dt class="text-muted-foreground">{{ t('common.created') }}</dt>
      <dd>{{ dateTime(shown.created_at, locale) }} · {{ shown.created_by_name }}</dd>
      <template v-if="shown.started_at">
        <dt class="text-muted-foreground">{{ t('job.started_at') }}</dt>
        <dd>{{ dateTime(shown.started_at, locale) }}</dd>
      </template>
      <template v-if="shown.finished_at">
        <dt class="text-muted-foreground">{{ t('job.finished_at') }}</dt>
        <dd>{{ dateTime(shown.finished_at, locale) }}</dd>
      </template>
      <template v-if="shown.status === 'queued'">
        <dt class="text-muted-foreground">{{ t('job.runAt') }}</dt>
        <dd>{{ dateTime(shown.run_at, locale) }}</dd>
      </template>
      <template v-if="shown.worker">
        <dt class="text-muted-foreground">{{ t('job.worker') }}</dt>
        <dd class="font-mono text-xs">{{ shown.worker }}</dd>
      </template>
    </dl>
    <template v-if="shown?.error">
      <h3 class="mt-6 mb-2 font-medium">{{ t('job.error') }}</h3>
      <CopyBlock
        :text="shown.error"
        max-height="max-h-60"
        class="border-destructive/30 bg-destructive/10 text-destructive"
      />
    </template>
    <template v-if="shown && Object.keys(shown.payload).length">
      <h3 class="mt-6 mb-2 font-medium">{{ t('job.payload') }}</h3>
      <CopyBlock :text="json(shown.payload)" max-height="max-h-72" />
    </template>
    <template v-if="shown?.result != null">
      <h3 class="mt-6 mb-2 font-medium">{{ t('job.result') }}</h3>
      <CopyBlock :text="json(shown.result)" max-height="max-h-72" />
    </template>
    <footer v-if="shown && manage" class="mt-6 flex gap-2">
      <Button
        v-if="shown.status === 'failed' || shown.status === 'cancelled'"
        :loading="retry.isPending.value"
        @click="retry.mutate(shown)"
      >
        <RotateCcw />{{ t('job.retry') }}
      </Button>
      <Button
        v-if="shown.status === 'queued' || shown.status === 'running'"
        variant="outline"
        :loading="cancel.isPending.value"
        @click="confirmCancel(shown)"
      >
        <Ban />{{ t('job.cancel') }}
      </Button>
    </footer>
  </Modal>
</template>
