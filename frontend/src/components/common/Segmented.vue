<script setup lang="ts">
import type { Component } from 'vue'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

const model = defineModel<string>({ required: true })
defineProps<{
  options: { value: string; label: string; icon?: Component }[]
  label: string
}>()
</script>

<!-- One choice of a few, all in sight. -->
<template>
  <ToggleGroup
    :model-value="model"
    type="single"
    variant="outline"
    :aria-label="label"
    class="max-w-full overflow-x-auto"
    @update:model-value="(value) => value !== undefined && (model = String(value))"
  >
    <ToggleGroupItem
      v-for="option in options"
      :key="option.value"
      :value="option.value"
      class="data-[state=on]:bg-primary/10 data-[state=on]:text-primary px-3"
    >
      <component :is="option.icon" v-if="option.icon" />{{ option.label }}
    </ToggleGroupItem>
  </ToggleGroup>
</template>
