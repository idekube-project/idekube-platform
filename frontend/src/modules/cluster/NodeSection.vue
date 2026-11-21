<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import type { Schemas } from '@/api/client'
import { Button } from '@/components/ui/button'

const props = defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
const { t } = useI18n()
const node = computed(() => props.workspace.extensions.cluster)
</script>

<template>
  <section v-if="node" class="bg-muted/50 space-y-2 rounded-lg p-3">
    <p>{{ t('modules.cluster.member', { cluster: node.cluster_name, rank: node.rank }) }}</p>
    <Button
      variant="outline"
      size="sm"
      :as="RouterLink"
      :to="{ name: 'clusters', query: { c: node.cluster_id } }"
      >{{ t('modules.cluster.open') }}</Button
    >
  </section>
</template>
