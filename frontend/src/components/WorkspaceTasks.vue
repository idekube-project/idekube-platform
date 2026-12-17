<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { tasksQuery } from '@/api/sidecar'
import QueryFailure from '@/components/common/QueryFailure.vue'
import CopyBlock from '@/components/CopyBlock.vue'
import { Badge } from '@/components/ui/badge'

const props = defineProps<{ workspace: string }>()
const { t } = useI18n()

const tasks = useQuery({
  ...tasksQuery(() => props.workspace),
  // Follow them while any runs.
  refetchInterval: (query) =>
    query.state.data?.some((task) => task.state === 'running' || task.state === 'pending')
      ? 5000
      : false,
  retry: 1,
})
const tones = { pending: 'muted', running: 'info', succeeded: 'soft', failed: 'danger' } as const
</script>

<template>
  <section v-if="tasks.error.value || tasks.data.value?.length" class="space-y-2.5">
    <h3 class="font-semibold">{{ t('tasks.title') }}</h3>
    <QueryFailure
      v-if="tasks.error.value"
      :title="t('table.loadFailed')"
      :error="tasks.error.value"
      @retry="tasks.refetch()"
    />
    <details
      v-for="task in tasks.data.value"
      :key="task.name"
      class="border-border rounded-lg border open:pb-2"
    >
      <summary class="flex cursor-pointer items-center gap-2.5 px-3 py-2">
        <span class="flex-1 font-mono text-xs font-medium">{{ task.name }}</span>
        <Badge v-if="task.root" variant="warning">{{ t('tasks.root') }}</Badge>
        <Badge :variant="tones[task.state]">
          {{ t(`tasks.${task.state}`)
          }}<template v-if="task.exit_code"> · {{ task.exit_code }}</template>
        </Badge>
      </summary>
      <CopyBlock v-if="task.log" :text="task.log" max-height="max-h-64" class="mx-3" />
      <p v-else class="text-muted-foreground px-3">{{ t('tasks.noOutput') }}</p>
    </details>
  </section>
</template>
