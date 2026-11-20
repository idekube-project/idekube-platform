<script setup lang="ts">
import { Check, Minus } from 'lucide-vue-next'
import { CheckboxIndicator, CheckboxRoot } from 'reka-ui'

const model = defineModel<boolean | 'indeterminate'>({ required: true })
</script>

<template>
  <CheckboxRoot
    v-model="model"
    class="border-input bg-card data-[state=checked]:border-primary data-[state=checked]:bg-primary data-[state=indeterminate]:border-primary data-[state=indeterminate]:bg-primary text-primary-foreground relative flex size-4 shrink-0 items-center justify-center rounded border transition-colors after:absolute after:-inset-2.5 disabled:cursor-not-allowed disabled:opacity-40"
  >
    <CheckboxIndicator>
      <Minus v-if="model === 'indeterminate'" class="size-3" :stroke-width="3" />
      <Check v-else class="size-3" :stroke-width="3" />
    </CheckboxIndicator>
  </CheckboxRoot>
</template>
