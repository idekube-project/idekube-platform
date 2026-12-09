<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Settings2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError } from '@/api/client'
import { apiQuery } from '@/api/query'
import Segmented from '@/components/common/Segmented.vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import MetricsChart from './MetricsChart.vue'
import { useUsageText } from './text'

type NodeMetric = 'cpu' | 'memory' | 'storage' | 'gpu'
type Span = '1h' | '6h' | '24h' | '7d'

const props = defineProps<{
  worker: string
  node: string
  span: Span
  hasStorage: boolean
  hasGpu: boolean
}>()

const { t } = useI18n()
const { can } = useMe()
const canConfigureObservability = computed(() => can('settings:read') && can('settings:write'))
const { cpu, memory } = useUsageText()

const metric = ref<NodeMetric>('cpu')
const options = computed(() => {
  const list: { value: NodeMetric; label: string }[] = [
    { value: 'cpu', label: t('modules.observability.of.cpu') },
    { value: 'memory', label: t('modules.observability.of.memory') },
  ]
  if (props.hasStorage) {
    list.push({ value: 'storage', label: t('modules.observability.of.storage') })
  }
  if (props.hasGpu) {
    list.push({ value: 'gpu', label: t('modules.observability.of.gpu') })
  }
  return list
})

watch([() => props.hasStorage, () => props.hasGpu], () => {
  if (!options.value.some((o) => o.value === metric.value)) {
    metric.value = 'cpu'
  }
})

const history = useQuery({
  ...apiQuery('/v1/usage/history', () => ({
    params: {
      query: {
        of: metric.value,
        span: props.span,
        worker: props.worker,
        node: props.node,
      },
    },
  })),
  retry: false,
  refetchInterval: ({ state }) => {
    const err = state.error
    if (!err) return 60_000
    if (err instanceof ApiError && err.code === 'prometheus_unset') return false
    if (err instanceof ApiError && err.code !== 'prometheus_unreachable' && !err.passing) {
      return false
    }
    return 60_000
  },
})

const unset = computed(
  () => history.error.value instanceof ApiError && history.error.value.code === 'prometheus_unset',
)

const formats: Record<NodeMetric, (v: number) => string> = {
  cpu: (v) => cpu(v * 1000),
  memory: (v) => memory(v / 2 ** 20),
  storage: (v) => memory(v / 2 ** 20),
  gpu: (v) => `${Math.round(v)}%`,
}
</script>

<template>
  <div class="border-border bg-muted/20 space-y-3 border-t px-4 py-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span class="text-muted-foreground text-xs font-medium">
        {{ t('modules.observability.nodeHistory') }}
      </span>
      <Segmented v-model="metric" :label="t('modules.observability.measure')" :options="options" />
    </div>
    <div v-if="unset" class="flex flex-wrap items-center justify-between gap-2">
      <p class="text-muted-foreground text-xs">
        {{ t('modules.observability.noHistory') }}
      </p>
      <Button v-if="canConfigureObservability" variant="outline" size="xs" as-child>
        <RouterLink to="/settings?section=observability">
          <Settings2 />{{ t('modules.observability.configureSettings') }}
        </RouterLink>
      </Button>
    </div>
    <div v-else-if="history.error.value" class="flex flex-wrap items-center gap-2">
      <p class="text-destructive flex-1 text-xs">
        {{ errorText(history.error.value) }}
      </p>
      <Button
        variant="outline"
        size="xs"
        :loading="history.isFetching.value"
        @click="history.refetch()"
      >
        {{ t('common.retry') }}
      </Button>
    </div>
    <Skeleton
      v-else-if="history.isPending.value && !history.data.value"
      class="h-40 w-full rounded-lg"
      aria-busy="true"
    />
    <MetricsChart
      v-else-if="history.data.value?.length"
      :lines="history.data.value.map((s) => ({ name: s.node || s.worker, points: s.points }))"
      :label="`${node} — ${t(`modules.observability.of.${metric}`)}`"
      :format="formats[metric]"
      :max="metric === 'gpu' ? 100 : undefined"
      :height="170"
    />
    <p v-else-if="history.data.value" class="text-muted-foreground text-xs">
      {{ t('modules.observability.nothingYet') }}
    </p>
  </div>
</template>
