<script setup lang="ts" generic="T extends { id: string }">
import { RadioGroupItem, RadioGroupRoot } from 'reka-ui'

const model = defineModel<string>()
defineProps<{ options: T[]; label: string }>()
defineSlots<{ default(props: { option: T }): unknown }>()
</script>

<template>
  <RadioGroupRoot v-model="model" required :aria-label="label" class="grid gap-3 sm:grid-cols-2">
    <RadioGroupItem
      v-for="option in options"
      :key="option.id"
      :value="option.id"
      class="border-input hover:border-muted-foreground data-[state=checked]:border-primary data-[state=checked]:bg-primary/5 data-[state=checked]:ring-primary flex min-w-0 flex-col rounded-lg border p-3.5 text-left transition-colors data-[state=checked]:ring-1"
    >
      <slot :option />
    </RadioGroupItem>
  </RadioGroupRoot>
</template>
