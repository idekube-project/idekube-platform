<script setup lang="ts">
import { Check, Minus } from 'lucide-vue-next'
import { CheckboxIndicator, CheckboxRoot } from 'reka-ui'

const model = defineModel<boolean | 'indeterminate'>({ required: true })
</script>

<template>
  <CheckboxRoot
    v-model="model"
    class="border-control bg-surface data-[state=checked]:border-brand data-[state=checked]:bg-brand data-[state=indeterminate]:border-brand data-[state=indeterminate]:bg-brand text-brand-fg relative flex size-4 shrink-0 items-center justify-center rounded border transition-colors after:absolute after:-inset-2.5 disabled:cursor-not-allowed disabled:opacity-40"
  >
    <CheckboxIndicator>
      <Minus v-if="model === 'indeterminate'" class="size-3" :stroke-width="3" />
      <Check v-else class="size-3" :stroke-width="3" />
    </CheckboxIndicator>
  </CheckboxRoot>
</template>
