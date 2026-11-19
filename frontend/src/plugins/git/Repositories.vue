<script setup lang="ts">
import { GitBranch } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'

const props = defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
const { t } = useI18n()
const repositories = computed(
  () =>
    (
      props.workspace.extensions.git as {
        repositories?: { url: string; ref?: string; dir?: string }[]
      }
    )?.repositories ?? [],
)
</script>

<template>
  <section v-if="repositories.length" class="space-y-2.5">
    <h3 class="font-semibold">{{ t('plugins.git.repositories') }}</h3>
    <ul class="space-y-1.5">
      <li v-for="repo in repositories" :key="repo.url" class="flex items-center gap-2">
        <GitBranch class="text-muted size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate font-mono text-xs">{{ repo.url }}</span>
        <span v-if="repo.ref" class="text-muted text-xs">{{ repo.ref }}</span>
        <span v-if="repo.dir" class="text-muted text-xs">→ ~/{{ repo.dir }}</span>
      </li>
    </ul>
    <p class="text-muted text-xs">{{ t('plugins.git.clonedOnce') }}</p>
  </section>
</template>
