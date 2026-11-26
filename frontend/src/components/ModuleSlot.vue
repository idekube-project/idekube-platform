<script setup lang="ts">
import { computed } from 'vue'
import { useModules } from '@/composables/modules'
import type { SlotName } from '@/modules/types'

defineOptions({ inheritAttrs: false })
// In the form that creates a workspace, each module is given what is asked
// of it under its name, and sets only that: two modules that change theirs
// at once cannot undo each other.
const props = withDefaults(
  defineProps<{ name: SlotName; extensions?: Record<string, unknown>; includePlugins?: boolean }>(),
  { includePlugins: true },
)
const emit = defineEmits<{ ask: [module: string, asked: unknown] }>()
const { parts } = useModules()
const shown = computed(() =>
  parts(props.name).filter((part) => props.includePlugins || !part.plugin),
)
</script>

<template>
  <component
    :is="part.component"
    v-for="part in shown"
    :key="part.module"
    v-bind="$attrs"
    :asked="extensions?.[part.module]"
    @update:asked="(asked: unknown) => emit('ask', part.module, asked)"
  />
</template>
