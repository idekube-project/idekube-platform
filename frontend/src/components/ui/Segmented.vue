<script setup lang="ts">
import { ToggleGroupItem, ToggleGroupRoot } from 'reka-ui'

const model = defineModel<string>({ required: true })
defineProps<{ options: { value: string; label: string }[]; label: string }>()
</script>

<template>
  <ToggleGroupRoot
    :model-value="model"
    type="single"
    :aria-label="label"
    class="bg-raised inline-flex h-9 shrink-0 rounded-md p-0.5"
    @update:model-value="(value) => value && (model = String(value))"
  >
    <ToggleGroupItem
      v-for="option in options"
      :key="option.value"
      :value="option.value"
      class="text-muted data-[state=on]:bg-surface data-[state=on]:text-fg rounded px-3 text-sm data-[state=on]:font-medium data-[state=on]:shadow-sm"
    >
      {{ option.label }}
    </ToggleGroupItem>
  </ToggleGroupRoot>
</template>
