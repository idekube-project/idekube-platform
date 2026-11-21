<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { Badge } from '@/components/ui/badge'

const props = defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
const { t } = useI18n()
const node = computed(() => props.workspace.extensions.cluster)
</script>

<template>
  <Badge v-if="node" variant="muted">
    {{ t('modules.cluster.nodeOf', { cluster: node.cluster_name, rank: node.rank }) }}
  </Badge>
</template>
