<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { call, sidecar } from '@/api/sidecar'
import Badge from '@/components/ui/Badge.vue'

const props = defineProps<{ workspace: string }>()
const { t } = useI18n()

const tasks = useQuery({
  queryKey: ['workspace-tasks', () => props.workspace],
  queryFn: async () => {
    const { client } = await sidecar(props.workspace)
    return call(client.GET('/.idekube/api/tasks'))
  },
  // Follow them while any runs.
  refetchInterval: (query) =>
    query.state.data?.some((task) => task.state === 'running' || task.state === 'pending')
      ? 5000
      : false,
  retry: 1,
})
const tones = { pending: 'neutral', running: 'info', succeeded: 'brand', failed: 'danger' } as const
</script>

<template>
  <section v-if="tasks.data.value?.length" class="space-y-2.5">
    <h3 class="font-semibold">{{ t('tasks.title') }}</h3>
    <details
      v-for="task in tasks.data.value"
      :key="task.name"
      class="border-line rounded-lg border open:pb-2"
    >
      <summary class="flex cursor-pointer items-center gap-2.5 px-3 py-2">
        <span class="flex-1 font-mono text-xs font-medium">{{ task.name }}</span>
        <Badge :tone="tones[task.state]">
          {{ t(`tasks.${task.state}`)
          }}<template v-if="task.exit_code"> · {{ task.exit_code }}</template>
        </Badge>
      </summary>
      <pre
        v-if="task.log"
        class="bg-bg mx-3 max-h-64 overflow-auto rounded-md p-2 font-mono text-xs leading-5 whitespace-pre-wrap"
        >{{ task.log }}</pre>
      <p v-else class="text-subtle px-3">{{ t('tasks.noOutput') }}</p>
    </details>
  </section>
</template>
