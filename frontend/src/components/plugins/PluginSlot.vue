<script setup lang="ts">
import { computed } from 'vue'
import { usePlugins } from '@/composables/plugins'
import type { SlotName } from '@/plugins/types'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ name: SlotName }>()
const { parts } = usePlugins()
const shown = computed(() => parts(props.name))
</script>

<template>
  <component :is="part.component" v-for="part in shown" :key="part.plugin" v-bind="$attrs" />
</template>
