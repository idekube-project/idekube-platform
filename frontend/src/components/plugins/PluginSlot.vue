<script setup lang="ts">
import { computed } from 'vue'
import { usePlugins } from '@/composables/plugins'
import type { SlotName } from '@/plugins/types'

defineOptions({ inheritAttrs: false })
// In the form that creates a workspace, each plugin is given what is asked
// of it under its name, and sets only that: two plugins that change theirs
// at once cannot undo each other.
const props = defineProps<{ name: SlotName; extensions?: Record<string, unknown> }>()
const emit = defineEmits<{ ask: [plugin: string, asked: unknown] }>()
const { parts } = usePlugins()
const shown = computed(() => parts(props.name))
</script>

<template>
  <component
    :is="part.component"
    v-for="part in shown"
    :key="part.plugin"
    v-bind="$attrs"
    :asked="extensions?.[part.plugin]"
    @update:asked="(asked: unknown) => emit('ask', part.plugin, asked)"
  />
</template>
