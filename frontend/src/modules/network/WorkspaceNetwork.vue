<script setup lang="ts">
import type { Schemas } from '@/api/client'
import Reachability from './Reachability.vue'

defineProps<{ workspace: Schemas['WorkspaceOut'] }>()
</script>

<template>
  <Reachability
    :owner="{ kind: 'workspace', id: workspace.id }"
    :team="workspace.team_id"
    :apart="[workspace.id]"
    :locked="!!workspace.managed"
  />
</template>
