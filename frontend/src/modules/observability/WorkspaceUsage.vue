<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import Meter from '@/components/common/Meter.vue'
import { useUsageText } from './text'

// What a running workspace uses now, of what it may.
const props = defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
const { t } = useI18n()
const { cpu, memory, rate } = useUsageText()
const running = computed(() => props.workspace.phase === 'running')
const { data: used } = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}/usage', () => ({
    params: { path: { workspace_id: props.workspace.id } },
  })),
  enabled: running,
  refetchInterval: 30_000,
})
const showGpu = computed(
  () => !!used.value && (used.value.gpu_busy_percent > 0 || used.value.gpu_memory_mb > 0),
)
</script>

<template>
  <section v-if="running && used?.measured" class="space-y-2.5">
    <h3 class="font-semibold">{{ t('modules.observability.usingNow') }}</h3>
    <div class="grid grid-cols-2 gap-4">
      <Meter
        :label="t('resources.cpu_m')"
        :used="used.cpu_m"
        :limit="workspace.cpu_m"
        :text="`${cpu(used.cpu_m)} / ${cpu(workspace.cpu_m)}`"
      />
      <Meter
        :label="t('resources.memory_mb')"
        :used="used.memory_mb"
        :limit="workspace.memory_mb"
        :text="`${memory(used.memory_mb)} / ${memory(workspace.memory_mb)}`"
      />
      <Meter
        v-if="showGpu"
        class="col-span-2"
        :label="t('modules.observability.of.gpu')"
        :used="used.gpu_busy_percent"
        :limit="100"
        :text="
          used.gpu_memory_mb > 0
            ? `${used.gpu_busy_percent}% · ${memory(used.gpu_memory_mb)}`
            : `${used.gpu_busy_percent}%`
        "
      />
    </div>
    <p class="text-muted-foreground text-xs">
      {{ t('modules.observability.traffic', { rx: rate(used.rx_bps), tx: rate(used.tx_bps) }) }}
    </p>
  </section>
</template>
