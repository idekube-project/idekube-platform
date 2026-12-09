<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  Activity,
  ChevronDown,
  ChevronUp,
  CircleAlert,
  Cpu,
  HardDrive,
  MemoryStick,
  RefreshCw,
  Server,
  Settings2,
} from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import Meter from '@/components/common/Meter.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'
import GaugePanel from './GaugePanel.vue'
import MetricsChart from './MetricsChart.vue'
import NodeHistoryPanel from './NodeHistoryPanel.vue'
import { useUsageText } from './text'

type Of = 'cpu' | 'memory' | 'storage' | 'gpu' | 'workspaces' | 'network'
type Span = '1h' | '6h' | '24h' | '7d'
type WorkspaceBy = 'cpu' | 'memory' | 'gpu'
const HISTORY_BACKOFF = [60_000, 120_000, 300_000] as const

const { t, locale } = useI18n()
const { can } = useMe()
const canConfigureObservability = computed(() => can('settings:read') && can('settings:write'))
const { cpu, memory, rate } = useUsageText()

const selectedWorker = ref('')
const of = ref<Of>('cpu')
const span = ref<Span>('24h')
const by = ref<WorkspaceBy>('cpu')
const volumeScope = ref<'all' | 'high'>('all')
const historyFailures = ref(0)
const expandedNodes = reactive(new Set<string>())

watch([of, span, selectedWorker], () => (historyFailures.value = 0))

const nodesQuery = useQuery({ ...apiQuery('/v1/usage/nodes'), refetchInterval: 60_000 })
const nodes = computed(() => nodesQuery.data.value ?? [])

const workerOptions = computed(() => {
  const seen = new Map<string, string>()
  for (const n of nodes.value) {
    if (!seen.has(n.worker)) seen.set(n.worker, n.worker_title || n.worker)
  }
  return [
    { value: '', label: t('modules.observability.allWorkers') },
    ...[...seen.entries()].map(([value, label]) => ({ value, label })),
  ]
})

const filteredNodes = computed(() =>
  selectedWorker.value ? nodes.value.filter((n) => n.worker === selectedWorker.value) : nodes.value,
)

const workers = computed(() => {
  const byWorker = new Map<string, typeof filteredNodes.value>()
  for (const n of filteredNodes.value) {
    byWorker.set(n.worker, [...(byWorker.get(n.worker) ?? []), n])
  }
  return [...byWorker.entries()].map(([name, list]) => ({
    name,
    title: list[0]!.worker_title,
    nodes: list,
  }))
})

const volumesQuery = useQuery({
  ...apiQuery('/v1/usage/volumes', () => ({ params: { query: { percent: 0, limit: 50 } } })),
  refetchInterval: 60_000,
})
const allVolumes = computed(() => {
  const list = volumesQuery.data.value ?? []
  return selectedWorker.value ? list.filter((v) => v.worker === selectedWorker.value) : list
})
const visibleVolumes = computed(() =>
  volumeScope.value === 'high'
    ? allVolumes.value.filter((v) => v.capacity_mb > 0 && (v.used_mb * 100) / v.capacity_mb >= 70)
    : allVolumes.value,
)

const busiestQuery = useQuery({
  ...apiQuery('/v1/usage/workspaces', () => ({
    params: { query: { by: by.value, limit: 20 } },
  })),
  refetchInterval: 60_000,
})
const busiest = computed(() => {
  const list = busiestQuery.data.value ?? []
  const filtered = selectedWorker.value
    ? list.filter((w) => w.worker === selectedWorker.value)
    : list
  return filtered.slice(0, 10)
})

const nodeHasStorage = (n: (typeof nodes.value)[number]) => n.fs_capacity_mb > 0
const nodeHasGpu = (n: (typeof nodes.value)[number]) =>
  n.gpu_count > 0 || n.gpu_busy_percent > 0 || n.gpu_memory_total_mb > 0

const hasNodeStorage = computed(() => filteredNodes.value.some(nodeHasStorage))
const hasVolumeStorage = computed(() => allVolumes.value.some((v) => v.capacity_mb > 0))
const hasStorage = computed(() => hasNodeStorage.value || hasVolumeStorage.value)
const hasGpu = computed(
  () =>
    filteredNodes.value.some(nodeHasGpu) ||
    busiest.value.some((w) => w.gpu_busy_percent > 0 || w.gpu_memory_mb > 0),
)

const metricOptions = computed(() => {
  const list: { value: Of; label: string }[] = [
    { value: 'cpu', label: t('modules.observability.of.cpu') },
    { value: 'memory', label: t('modules.observability.of.memory') },
  ]
  if (hasStorage.value) {
    list.push({ value: 'storage', label: t('modules.observability.of.storage') })
  }
  if (hasGpu.value) {
    list.push({ value: 'gpu', label: t('modules.observability.of.gpu') })
  }
  list.push(
    { value: 'workspaces', label: t('modules.observability.of.workspaces') },
    { value: 'network', label: t('modules.observability.of.network') },
  )
  return list
})

watch([hasStorage, hasGpu], () => {
  if (!metricOptions.value.some((o) => o.value === of.value)) of.value = 'cpu'
  if (by.value === 'gpu' && !hasGpu.value) by.value = 'cpu'
})

const history = useQuery({
  ...apiQuery('/v1/usage/history', () => ({
    params: {
      query: {
        of: of.value,
        span: span.value,
        worker: selectedWorker.value || undefined,
      },
    },
  })),
  queryFn: async ({ signal }) => {
    try {
      const data = await unwrap(
        api.GET('/v1/usage/history', {
          params: {
            query: {
              of: of.value,
              span: span.value,
              worker: selectedWorker.value || undefined,
            },
          },
          signal,
        }),
      )
      historyFailures.value = 0
      return data
    } catch (error) {
      if (!(error instanceof DOMException && error.name === 'AbortError')) {
        historyFailures.value += 1
      }
      throw error
    }
  },
  retry: false,
  refetchInterval: ({ state }) => {
    const err = state.error
    if (!err) return 60_000
    if (err instanceof ApiError && err.code === 'prometheus_unset') return false
    if (err instanceof ApiError && err.code !== 'prometheus_unreachable' && !err.passing) {
      return false
    }
    return HISTORY_BACKOFF[
      Math.min(Math.max(historyFailures.value - 1, 0), HISTORY_BACKOFF.length - 1)
    ]
  },
})

const unset = computed(
  () => history.error.value instanceof ApiError && history.error.value.code === 'prometheus_unset',
)

const formats: Record<Of, (v: number) => string> = {
  cpu: (v) => cpu(v * 1000),
  memory: (v) => memory(v / 2 ** 20),
  storage: (v) => memory(v / 2 ** 20),
  gpu: (v) => `${Math.round(v)}%`,
  workspaces: (v) => String(Math.round(v)),
  network: rate,
}

const pct = (used: number, limit: number) => (limit > 0 ? Math.round((used / limit) * 100) : 0)

const summary = computed(() => {
  let cpuUsed = 0
  let cpuCap = 0
  let memUsed = 0
  let memCap = 0
  let fsUsed = 0
  let fsCap = 0
  let gpuCount = 0
  let gpuAllocated = 0
  let gpuBusySum = 0
  let gpuBusyNodes = 0
  let gpuMemUsed = 0
  let gpuMemTotal = 0

  for (const n of filteredNodes.value) {
    cpuUsed += n.cpu_m
    cpuCap += n.allocatable_cpu_m
    memUsed += n.memory_mb
    memCap += n.allocatable_memory_mb
    fsUsed += n.fs_used_mb
    fsCap += n.fs_capacity_mb
    gpuCount += n.gpu_count
    gpuAllocated += n.gpu_used
    gpuMemUsed += n.gpu_memory_used_mb
    gpuMemTotal += n.gpu_memory_total_mb
    if (n.gpu_busy_percent > 0 || n.gpu_memory_total_mb > 0) {
      gpuBusySum += n.gpu_busy_percent
      gpuBusyNodes += 1
    }
  }

  let volUsed = 0
  let volCap = 0
  for (const v of allVolumes.value) {
    volUsed += v.used_mb
    volCap += v.capacity_mb
  }

  const gpuAvgBusy = gpuBusyNodes > 0 ? Math.round(gpuBusySum / gpuBusyNodes) : 0
  const gpuPercent = gpuBusyNodes > 0 ? gpuAvgBusy : pct(gpuAllocated, gpuCount)

  return {
    cpuUsed,
    cpuCap,
    cpuPct: pct(cpuUsed, cpuCap),
    memUsed,
    memCap,
    memPct: pct(memUsed, memCap),
    fsUsed,
    fsCap,
    fsPct: pct(fsUsed, fsCap),
    volUsed,
    volCap,
    volPct: pct(volUsed, volCap),
    gpuCount,
    gpuAllocated,
    gpuAvgBusy,
    gpuBusyNodes,
    gpuPercent,
    gpuMemUsed,
    gpuMemTotal,
  }
})

const summaryCols = computed(() => {
  const count = 2 + (hasStorage.value ? 1 : 0) + (hasGpu.value ? 1 : 0)
  return count === 4 ? 'xl:grid-cols-4' : count === 3 ? 'xl:grid-cols-3' : 'xl:grid-cols-2'
})

function nodeGpuPercent(n: (typeof nodes.value)[number]): number {
  if (n.gpu_busy_percent > 0 || n.gpu_memory_total_mb > 0) return n.gpu_busy_percent
  return pct(n.gpu_used, n.gpu_count)
}

function nodeGpuDetail(n: (typeof nodes.value)[number]): string {
  if (n.gpu_count > 0) {
    return t('modules.observability.gpuAllocated', { used: n.gpu_used, total: n.gpu_count })
  }
  return `${n.gpu_busy_percent}%`
}

function nodeGpuSubdetail(n: (typeof nodes.value)[number]): string | undefined {
  if (n.gpu_memory_total_mb > 0) {
    return `${memory(n.gpu_memory_used_mb)} / ${memory(n.gpu_memory_total_mb)}`
  }
  return undefined
}

function nodeKey(worker: string, node: string) {
  return `${worker}/${node}`
}

function toggleNode(worker: string, node: string) {
  const key = nodeKey(worker, node)
  if (expandedNodes.has(key)) expandedNodes.delete(key)
  else expandedNodes.add(key)
}

const refreshing = computed(
  () =>
    nodesQuery.isFetching.value ||
    history.isFetching.value ||
    busiestQuery.isFetching.value ||
    volumesQuery.isFetching.value,
)

function refreshAll() {
  void Promise.all([
    nodesQuery.refetch(),
    history.refetch(),
    busiestQuery.refetch(),
    volumesQuery.refetch(),
  ])
}
</script>

<template>
  <div class="space-y-4">
    <section
      class="border-border bg-card flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3"
    >
      <div class="flex flex-wrap items-center gap-3">
        <div class="w-48">
          <OptionSelect
            v-model="selectedWorker"
            :options="workerOptions"
            :aria-label="t('modules.observability.workerFilter')"
          />
        </div>
        <span class="text-muted-foreground text-xs tabular-nums">
          {{
            t('modules.observability.scopeSummary', {
              workers: workers.length,
              nodes: filteredNodes.length,
            })
          }}
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Segmented
          v-model="span"
          :label="t('modules.observability.span')"
          :options="(['1h', '6h', '24h', '7d'] as const).map((value) => ({ value, label: value }))"
        />
        <Button
          variant="outline"
          size="sm"
          :loading="refreshing"
          :aria-label="t('modules.observability.refresh')"
          @click="refreshAll"
        >
          <RefreshCw aria-hidden="true" />
          {{ t('modules.observability.refresh') }}
        </Button>
      </div>
    </section>

    <section
      v-if="nodesQuery.isPending.value && !nodesQuery.data.value"
      class="grid gap-4 sm:grid-cols-2"
      aria-busy="true"
    >
      <Skeleton v-for="n in 2" :key="n" class="h-28 rounded-xl" />
    </section>

    <section
      v-else-if="filteredNodes.length || hasVolumeStorage"
      class="grid gap-4 sm:grid-cols-2"
      :class="summaryCols"
    >
      <div class="border-border bg-card space-y-2.5 rounded-xl border p-4">
        <div class="flex items-center justify-between">
          <span
            class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase"
          >
            <Cpu class="size-3.5" aria-hidden="true" />
            {{ t('modules.observability.of.cpu') }}
          </span>
          <span class="text-foreground text-xl font-semibold tabular-nums"
            >{{ summary.cpuPct }}%</span
          >
        </div>
        <Meter
          :label="t('modules.observability.clusterCpu')"
          :used="summary.cpuUsed"
          :limit="summary.cpuCap"
          :text="`${cpu(summary.cpuUsed)} / ${cpu(summary.cpuCap)}`"
        />
      </div>

      <div class="border-border bg-card space-y-2.5 rounded-xl border p-4">
        <div class="flex items-center justify-between">
          <span
            class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase"
          >
            <MemoryStick class="size-3.5" aria-hidden="true" />
            {{ t('modules.observability.of.memory') }}
          </span>
          <span class="text-foreground text-xl font-semibold tabular-nums"
            >{{ summary.memPct }}%</span
          >
        </div>
        <Meter
          :label="t('modules.observability.clusterMemory')"
          :used="summary.memUsed"
          :limit="summary.memCap"
          :text="`${memory(summary.memUsed)} / ${memory(summary.memCap)}`"
        />
      </div>

      <div v-if="hasStorage" class="border-border bg-card space-y-2.5 rounded-xl border p-4">
        <div class="flex items-center justify-between">
          <span
            class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase"
          >
            <HardDrive class="size-3.5" aria-hidden="true" />
            {{ t('modules.observability.of.storage') }}
          </span>
          <span class="text-foreground text-xl font-semibold tabular-nums">
            {{ hasNodeStorage ? summary.fsPct : summary.volPct }}%
          </span>
        </div>
        <Meter
          v-if="hasNodeStorage"
          :label="t('modules.observability.nodeStorage')"
          :used="summary.fsUsed"
          :limit="summary.fsCap"
          :text="`${memory(summary.fsUsed)} / ${memory(summary.fsCap)}`"
        />
        <Meter
          v-else
          :label="t('modules.observability.volumeStorage')"
          :used="summary.volUsed"
          :limit="summary.volCap"
          :text="`${memory(summary.volUsed)} / ${memory(summary.volCap)}`"
        />
        <p
          v-if="hasNodeStorage && hasVolumeStorage"
          class="text-muted-foreground text-xs tabular-nums"
        >
          {{
            t('modules.observability.volumesSummary', {
              used: memory(summary.volUsed),
              capacity: memory(summary.volCap),
            })
          }}
        </p>
      </div>

      <div v-if="hasGpu" class="border-border bg-card space-y-2.5 rounded-xl border p-4">
        <div class="flex items-center justify-between">
          <span
            class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase"
          >
            <Activity class="size-3.5" aria-hidden="true" />
            {{ t('modules.observability.of.gpu') }}
          </span>
          <span class="text-foreground text-xl font-semibold tabular-nums"
            >{{ summary.gpuPercent }}%</span
          >
        </div>
        <Meter
          :label="
            summary.gpuBusyNodes > 0
              ? t('modules.observability.gpuUtilization')
              : t('modules.observability.gpuAllocation')
          "
          :used="summary.gpuBusyNodes > 0 ? summary.gpuAvgBusy : summary.gpuAllocated"
          :limit="summary.gpuBusyNodes > 0 ? 100 : Math.max(summary.gpuCount, 1)"
          :text="
            summary.gpuCount > 0
              ? t('modules.observability.gpuAllocated', {
                  used: summary.gpuAllocated,
                  total: summary.gpuCount,
                })
              : `${summary.gpuAvgBusy}%`
          "
        />
        <p v-if="summary.gpuMemTotal > 0" class="text-muted-foreground text-xs tabular-nums">
          {{
            t('modules.observability.gpuMemory', {
              used: memory(summary.gpuMemUsed),
              total: memory(summary.gpuMemTotal),
            })
          }}
        </p>
      </div>
    </section>

    <section class="border-border bg-card space-y-4 rounded-xl border p-5">
      <header class="flex flex-wrap items-center gap-3">
        <h2 class="flex-1 text-base font-semibold">{{ t('modules.observability.overTime') }}</h2>
        <Segmented
          v-model="of"
          :label="t('modules.observability.measure')"
          :options="metricOptions"
        />
      </header>
      <div v-if="unset" class="flex flex-wrap items-center justify-between gap-3">
        <p class="text-muted-foreground text-sm">
          {{ t('modules.observability.noHistory') }}
        </p>
        <Button v-if="canConfigureObservability" variant="outline" size="sm" as-child>
          <RouterLink to="/settings?section=observability">
            <Settings2 />{{ t('modules.observability.configureSettings') }}
          </RouterLink>
        </Button>
      </div>
      <div v-else-if="history.error.value" class="flex flex-wrap items-center gap-3">
        <p class="text-destructive flex-1 text-sm">{{ errorText(history.error.value) }}</p>
        <Button
          variant="outline"
          size="sm"
          :loading="history.isFetching.value"
          @click="history.refetch()"
        >
          {{ t('common.retry') }}
        </Button>
      </div>
      <Skeleton
        v-else-if="history.isPending.value && !history.data.value"
        class="h-56 w-full rounded-lg"
        aria-busy="true"
      />
      <MetricsChart
        v-else-if="history.data.value?.length"
        :lines="history.data.value.map((s) => ({ name: s.worker, points: s.points }))"
        :label="t(`modules.observability.of.${of}`)"
        :format="formats[of]"
        :max="of === 'gpu' ? 100 : undefined"
      />
      <p v-else-if="history.data.value" class="text-muted-foreground text-sm">
        {{ t('modules.observability.nothingYet') }}
      </p>
    </section>

    <section class="space-y-4">
      <header class="flex items-center justify-between gap-3">
        <h2 class="text-base font-semibold">{{ t('modules.observability.nodes') }}</h2>
      </header>
      <div
        v-if="nodesQuery.isPending.value && !nodesQuery.data.value"
        class="grid gap-4 lg:grid-cols-2"
        aria-busy="true"
      >
        <Skeleton v-for="n in 2" :key="n" class="h-44 rounded-xl" />
      </div>
      <div
        v-else-if="nodesQuery.error.value && !nodesQuery.data.value"
        class="border-border bg-card rounded-xl border p-5"
      >
        <State
          :icon="CircleAlert"
          tone="danger"
          :title="t('table.loadFailed')"
          :body="errorText(nodesQuery.error.value)"
        >
          <Button
            variant="outline"
            size="sm"
            :loading="nodesQuery.isFetching.value"
            @click="nodesQuery.refetch()"
          >
            {{ t('common.retry') }}
          </Button>
        </State>
      </div>
      <div
        v-else-if="nodesQuery.data.value && !filteredNodes.length"
        class="border-border bg-card rounded-xl border p-5"
      >
        <State
          :icon="Activity"
          :title="t('modules.observability.noNodes')"
          :body="t('modules.observability.noNodesBody')"
        />
      </div>
      <div v-for="w in workers" :key="w.name" class="space-y-3">
        <div class="flex items-center gap-2">
          <h3 class="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
            {{ w.title || w.name }}
          </h3>
          <Badge variant="secondary">{{ w.nodes.length }}</Badge>
        </div>
        <div class="grid gap-4 lg:grid-cols-2">
          <article
            v-for="n in w.nodes"
            :key="n.name"
            class="border-border bg-card overflow-hidden rounded-xl border"
          >
            <header
              class="border-border bg-muted/30 flex flex-wrap items-center justify-between gap-2 border-b px-4 py-2.5"
            >
              <div class="flex min-w-0 items-center gap-2">
                <Server class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
                <span class="truncate font-mono text-xs font-semibold">{{ n.name }}</span>
              </div>
              <div class="flex items-center gap-2">
                <span class="text-muted-foreground text-[11px] tabular-nums">
                  {{ relativeTime(n.at, locale) }}
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-xs"
                  :aria-expanded="expandedNodes.has(nodeKey(w.name, n.name))"
                  @click="toggleNode(w.name, n.name)"
                >
                  <component
                    :is="expandedNodes.has(nodeKey(w.name, n.name)) ? ChevronUp : ChevronDown"
                    class="size-3.5"
                    aria-hidden="true"
                  />
                  {{ t('modules.observability.history') }}
                </Button>
              </div>
            </header>
            <div
              class="grid grid-cols-2 gap-3 p-4"
              :class="{
                'sm:grid-cols-3':
                  (nodeHasStorage(n) && !nodeHasGpu(n)) || (!nodeHasStorage(n) && nodeHasGpu(n)),
                'sm:grid-cols-4': nodeHasStorage(n) && nodeHasGpu(n),
              }"
            >
              <GaugePanel
                :label="t('resources.cpu_m')"
                :percent="pct(n.cpu_m, n.allocatable_cpu_m)"
                :detail="`${cpu(n.cpu_m)} / ${cpu(n.allocatable_cpu_m)}`"
              />
              <GaugePanel
                :label="t('resources.memory_mb')"
                :percent="pct(n.memory_mb, n.allocatable_memory_mb)"
                :detail="`${memory(n.memory_mb)} / ${memory(n.allocatable_memory_mb)}`"
              />
              <GaugePanel
                v-if="nodeHasStorage(n)"
                :label="t('modules.observability.of.storage')"
                :percent="pct(n.fs_used_mb, n.fs_capacity_mb)"
                :detail="`${memory(n.fs_used_mb)} / ${memory(n.fs_capacity_mb)}`"
              />
              <GaugePanel
                v-if="nodeHasGpu(n)"
                :label="t('modules.observability.of.gpu')"
                :percent="nodeGpuPercent(n)"
                :detail="nodeGpuDetail(n)"
                :subdetail="nodeGpuSubdetail(n)"
              />
            </div>
            <NodeHistoryPanel
              v-if="expandedNodes.has(nodeKey(w.name, n.name))"
              :worker="w.name"
              :node="n.name"
              :span="span"
              :has-storage="nodeHasStorage(n)"
              :has-gpu="nodeHasGpu(n)"
            />
          </article>
        </div>
      </div>
    </section>

    <div class="grid gap-4 xl:grid-cols-2">
      <section class="border-border bg-card space-y-3 rounded-xl border p-5">
        <header class="flex flex-wrap items-center gap-3">
          <h2 class="flex-1 text-base font-semibold">{{ t('modules.observability.busiest') }}</h2>
          <Segmented
            v-model="by"
            :label="t('modules.observability.measure')"
            :options="[
              { value: 'cpu', label: t('resources.cpu_m') },
              { value: 'memory', label: t('resources.memory_mb') },
              ...(hasGpu
                ? [{ value: 'gpu' as const, label: t('modules.observability.of.gpu') }]
                : []),
            ]"
          />
        </header>
        <div
          v-if="busiestQuery.isPending.value && !busiestQuery.data.value"
          class="space-y-3"
          aria-busy="true"
        >
          <Skeleton v-for="n in 3" :key="n" class="h-14 w-full rounded-md" />
        </div>
        <div
          v-else-if="busiestQuery.error.value && !busiestQuery.data.value"
          class="flex flex-wrap items-center gap-3 text-sm"
        >
          <p class="text-destructive flex-1">{{ errorText(busiestQuery.error.value) }}</p>
          <Button
            variant="outline"
            size="sm"
            :loading="busiestQuery.isFetching.value"
            @click="busiestQuery.refetch()"
          >
            {{ t('common.retry') }}
          </Button>
        </div>
        <p
          v-else-if="busiestQuery.data.value && !busiest.length"
          class="text-muted-foreground text-sm"
        >
          {{ t('modules.observability.noneRunning') }}
        </p>
        <ul v-else class="divide-border divide-y">
          <li v-for="w in busiest" :key="w.id" class="space-y-1.5 py-2.5">
            <div class="flex items-baseline gap-2">
              <RouterLink :to="`/?ws=${w.id}`" class="truncate font-medium hover:underline">
                {{ w.name }}
              </RouterLink>
              <span class="text-muted-foreground truncate text-xs">
                {{ w.team_name }} · {{ w.worker }}
              </span>
            </div>
            <Meter
              v-if="by === 'cpu'"
              :label="t('resources.cpu_m')"
              :used="w.cpu_m"
              :limit="w.limit_cpu_m"
              :text="`${cpu(w.cpu_m)} / ${cpu(w.limit_cpu_m)}`"
            />
            <Meter
              v-else-if="by === 'memory'"
              :label="t('resources.memory_mb')"
              :used="w.memory_mb"
              :limit="w.limit_memory_mb"
              :text="`${memory(w.memory_mb)} / ${memory(w.limit_memory_mb)}`"
            />
            <Meter
              v-else
              :label="t('modules.observability.of.gpu')"
              :used="w.gpu_busy_percent"
              :limit="100"
              :text="
                w.gpu_memory_mb > 0
                  ? `${w.gpu_busy_percent}% · ${memory(w.gpu_memory_mb)}`
                  : `${w.gpu_busy_percent}%`
              "
            />
            <p class="text-muted-foreground text-xs">
              {{ t('modules.observability.traffic', { rx: rate(w.rx_bps), tx: rate(w.tx_bps) }) }}
            </p>
          </li>
        </ul>
      </section>

      <section class="border-border bg-card space-y-3 rounded-xl border p-5">
        <header class="flex flex-wrap items-center gap-3">
          <h2 class="flex-1 text-base font-semibold">
            {{ t('modules.observability.storageVolumes') }}
          </h2>
          <Segmented
            v-model="volumeScope"
            :label="t('modules.observability.volumeFilter')"
            :options="[
              { value: 'all', label: t('modules.observability.allVolumes') },
              { value: 'high', label: t('modules.observability.highVolumes') },
            ]"
          />
        </header>
        <div
          v-if="volumesQuery.isPending.value && !volumesQuery.data.value"
          class="space-y-3"
          aria-busy="true"
        >
          <Skeleton v-for="n in 3" :key="n" class="h-14 w-full rounded-md" />
        </div>
        <div
          v-else-if="volumesQuery.error.value && !volumesQuery.data.value"
          class="flex flex-wrap items-center gap-3 text-sm"
        >
          <p class="text-destructive flex-1">{{ errorText(volumesQuery.error.value) }}</p>
          <Button
            variant="outline"
            size="sm"
            :loading="volumesQuery.isFetching.value"
            @click="volumesQuery.refetch()"
          >
            {{ t('common.retry') }}
          </Button>
        </div>
        <State
          v-else-if="volumesQuery.data.value && !visibleVolumes.length"
          :icon="HardDrive"
          :title="
            volumeScope === 'high'
              ? t('modules.observability.noneFull')
              : t('modules.observability.noVolumes')
          "
        />
        <ul v-else class="divide-border divide-y">
          <li v-for="v in visibleVolumes" :key="v.id" class="space-y-1.5 py-2.5">
            <div class="flex items-baseline gap-2">
              <RouterLink
                :to="`/volumes/${v.id}/edit`"
                class="truncate font-medium hover:underline"
              >
                {{ v.name }}
              </RouterLink>
              <span class="text-muted-foreground truncate text-xs">
                {{ v.team_name }} · {{ v.worker }} · {{ relativeTime(v.at, locale) }}
              </span>
            </div>
            <Meter
              :label="t('modules.observability.used')"
              :used="v.used_mb"
              :limit="v.capacity_mb"
              :text="`${memory(v.used_mb)} / ${memory(v.capacity_mb)}`"
            />
          </li>
        </ul>
      </section>
    </div>
  </div>
</template>
