<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { GitBranch } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { tasksQuery } from '@/api/sidecar'
import { Badge } from '@/components/ui/badge'

const props = defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
const { t } = useI18n()
const repositories = computed(() => props.workspace.extensions.git?.repositories ?? [])

// How each clone went, as the workspace's tasks tell while it runs: the step
// of a repository is named after where it goes.
const running = computed(
  () =>
    props.workspace.phase === 'running' && !!props.workspace.url && repositories.value.length > 0,
)
const tasks = useQuery({
  ...tasksQuery(() => props.workspace.id),
  enabled: running,
  retry: 1,
})
const dirOf = (repo: { url: string; dir?: string }) =>
  repo.dir || (repo.url.replace(/\/+$/, '').split('/').pop() ?? '').replace(/\.git$/, '')
const stateOf = (repo: { url: string; dir?: string }) =>
  tasks.data.value?.find((task) => task.name === `git-${dirOf(repo).replaceAll('/', '-')}`)?.state
const shown = {
  pending: { tone: 'muted', label: 'modules.git.cloning' },
  running: { tone: 'info', label: 'modules.git.cloning' },
  succeeded: { tone: 'soft', label: 'modules.git.cloned' },
  failed: { tone: 'danger', label: 'modules.git.cloneFailed' },
} as const
</script>

<template>
  <section v-if="repositories.length" class="space-y-2.5">
    <h3 class="font-semibold">{{ t('modules.git.repositories') }}</h3>
    <ul class="space-y-1.5">
      <li v-for="repo in repositories" :key="repo.url" class="flex items-center gap-2">
        <GitBranch class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate font-mono text-xs">{{ repo.url }}</span>
        <span v-if="repo.ref" class="text-muted-foreground text-xs">{{ repo.ref }}</span>
        <span class="text-muted-foreground text-xs">→ ~/{{ dirOf(repo) }}</span>
        <Badge v-if="stateOf(repo)" :variant="shown[stateOf(repo)!].tone">
          {{ t(shown[stateOf(repo)!].label) }}
        </Badge>
      </li>
    </ul>
    <p class="text-muted-foreground text-xs">{{ t('modules.git.clonedOnce') }}</p>
  </section>
</template>
