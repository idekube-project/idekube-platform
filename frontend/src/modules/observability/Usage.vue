<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Activity, HardDrive } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import LineChart from '@/components/common/LineChart.vue'
import Meter from '@/components/common/Meter.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'
import { useUsageText } from './text'

type Of = 'cpu' | 'memory' | 'workspaces' | 'network'
type Span = '1h' | '6h' | '24h' | '7d'
const HISTORY_BACKOFF = [60_000, 120_000, 300_000] as const

const { t, locale } = useI18n()
const { cpu, memory, rate } = useUsageText()

const of = ref<Of>('cpu')
const span = ref<Span>('24h')
const historyFailures = ref(0)
watch([of, span], () => (historyFailures.value = 0))

const history = useQuery({
  ...apiQuery('/v1/usage/history', () => ({
    params: { query: { of: of.value, span: span.value } },
  })),
  queryFn: async ({ signal }) => {
    try {
      const data = await unwrap(
        api.GET('/v1/usage/history', {
          params: { query: { of: of.value, span: span.value } },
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
  workspaces: (v) => String(Math.round(v)),
  network: rate,
}

const { data: nodes } = useQuery({ ...apiQuery('/v1/usage/nodes'), refetchInterval: 60_000 })
const workers = computed(() => {
  const by = new Map<string, NonNullable<typeof nodes.value>>()
  for (const n of nodes.value ?? []) by.set(n.worker, [...(by.get(n.worker) ?? []), n])
  return [...by.entries()].map(([name, list]) => ({
    name,
    title: list[0]!.worker_title,
    nodes: list,
  }))
})

const by = ref<'cpu' | 'memory'>('cpu')
const { data: busiest } = useQuery({
  ...apiQuery('/v1/usage/workspaces', () => ({ params: { query: { by: by.value, limit: 10 } } })),
  refetchInterval: 60_000,
})
const { data: fullest } = useQuery({
  ...apiQuery('/v1/usage/volumes', () => ({ params: { query: { percent: 70, limit: 10 } } })),
})
</script>

<template>
  <div class="space-y-4">
    <section class="border-border bg-card space-y-4 rounded-xl border p-5">
      <header class="flex flex-wrap items-center gap-3">
        <h2 class="flex-1 text-base font-semibold">{{ t('modules.observability.overTime') }}</h2>
        <Segmented
          v-model="of"
          :label="t('modules.observability.measure')"
          :options="
            (['cpu', 'memory', 'workspaces', 'network'] as const).map((value) => ({
              value,
              label: t(`modules.observability.of.${value}`),
            }))
          "
        />
        <Segmented
          v-model="span"
          :label="t('modules.observability.span')"
          :options="(['1h', '6h', '24h', '7d'] as const).map((value) => ({ value, label: value }))"
        />
      </header>
      <p v-if="unset" class="text-muted-foreground">{{ t('modules.observability.noHistory') }}</p>
      <div v-else-if="history.error.value" class="flex flex-wrap items-center gap-3">
        <p class="text-destructive flex-1">{{ errorText(history.error.value) }}</p>
        <Button
          variant="outline"
          size="sm"
          :loading="history.isFetching.value"
          @click="history.refetch()"
        >
          {{ t('common.retry') }}
        </Button>
      </div>
      <LineChart
        v-else-if="history.data.value?.length"
        :lines="history.data.value.map((s) => ({ name: s.worker, points: s.points }))"
        :label="t(`modules.observability.of.${of}`)"
        :format="formats[of]"
      />
      <p v-else-if="history.data.value" class="text-muted-foreground">
        {{ t('modules.observability.nothingYet') }}
      </p>
    </section>

    <section class="border-border bg-card space-y-4 rounded-xl border p-5">
      <h2 class="text-base font-semibold">{{ t('modules.observability.nodes') }}</h2>
      <State
        v-if="nodes && !nodes.length"
        :icon="Activity"
        :title="t('modules.observability.noNodes')"
        :body="t('modules.observability.noNodesBody')"
      />
      <div v-for="w in workers" :key="w.name" class="space-y-2">
        <h3 class="text-muted-foreground text-xs font-medium">{{ w.title || w.name }}</h3>
        <ul class="divide-border divide-y">
          <li
            v-for="n in w.nodes"
            :key="n.name"
            class="grid items-center gap-4 py-2.5 sm:grid-cols-[minmax(0,12rem)_1fr_1fr]"
          >
            <span class="truncate font-mono text-xs">{{ n.name }}</span>
            <Meter
              :label="t('resources.cpu_m')"
              :used="n.cpu_m"
              :limit="n.allocatable_cpu_m"
              :text="`${cpu(n.cpu_m)} / ${cpu(n.allocatable_cpu_m)}`"
            />
            <Meter
              :label="t('resources.memory_mb')"
              :used="n.memory_mb"
              :limit="n.allocatable_memory_mb"
              :text="`${memory(n.memory_mb)} / ${memory(n.allocatable_memory_mb)}`"
            />
          </li>
        </ul>
      </div>
    </section>

    <div class="grid gap-4 xl:grid-cols-2">
      <section class="border-border bg-card space-y-3 rounded-xl border p-5">
        <header class="flex items-center gap-3">
          <h2 class="flex-1 text-base font-semibold">{{ t('modules.observability.busiest') }}</h2>
          <Segmented
            v-model="by"
            :label="t('modules.observability.measure')"
            :options="[
              { value: 'cpu', label: t('resources.cpu_m') },
              { value: 'memory', label: t('resources.memory_mb') },
            ]"
          />
        </header>
        <p v-if="busiest && !busiest.length" class="text-muted-foreground">
          {{ t('modules.observability.noneRunning') }}
        </p>
        <ul class="divide-border divide-y">
          <li v-for="w in busiest" :key="w.id" class="space-y-1.5 py-2.5">
            <div class="flex items-baseline gap-2">
              <RouterLink :to="`/?ws=${w.id}`" class="truncate font-medium hover:underline">{{
                w.name
              }}</RouterLink>
              <span class="text-muted-foreground truncate text-xs"
                >{{ w.team_name }} · {{ w.worker }}</span
              >
            </div>
            <Meter
              v-if="by === 'cpu'"
              :label="t('resources.cpu_m')"
              :used="w.cpu_m"
              :limit="w.limit_cpu_m"
              :text="`${cpu(w.cpu_m)} / ${cpu(w.limit_cpu_m)}`"
            />
            <Meter
              v-else
              :label="t('resources.memory_mb')"
              :used="w.memory_mb"
              :limit="w.limit_memory_mb"
              :text="`${memory(w.memory_mb)} / ${memory(w.limit_memory_mb)}`"
            />
            <p class="text-muted-foreground text-xs">
              {{ t('modules.observability.traffic', { rx: rate(w.rx_bps), tx: rate(w.tx_bps) }) }}
            </p>
          </li>
        </ul>
      </section>

      <section class="border-border bg-card space-y-3 rounded-xl border p-5">
        <h2 class="text-base font-semibold">{{ t('modules.observability.fullest') }}</h2>
        <State
          v-if="fullest && !fullest.length"
          :icon="HardDrive"
          :title="t('modules.observability.noneFull')"
        />
        <ul class="divide-border divide-y">
          <li v-for="v in fullest" :key="v.id" class="space-y-1.5 py-2.5">
            <div class="flex items-baseline gap-2">
              <RouterLink
                :to="`/volumes/${v.id}/edit`"
                class="truncate font-medium hover:underline"
                >{{ v.name }}</RouterLink
              >
              <span class="text-muted-foreground truncate text-xs"
                >{{ v.team_name }} · {{ v.worker }} · {{ relativeTime(v.at, locale) }}</span
              >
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
