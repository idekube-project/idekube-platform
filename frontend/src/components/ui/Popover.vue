<script setup lang="ts">
import { PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from 'reka-ui'

// Attributes, a width for one, are the panel's.
defineOptions({ inheritAttrs: false })
defineProps<{ align?: 'start' | 'center' | 'end' }>()
const open = defineModel<boolean>('open', { default: false })
</script>

<!-- A panel that opens from what the trigger slot holds; the default slot is its content. -->
<template>
  <PopoverRoot v-model:open="open">
    <PopoverTrigger as-child><slot name="trigger" /></PopoverTrigger>
    <PopoverPortal>
      <PopoverContent v-bind="$attrs" :align="align ?? 'end'" :side-offset="4" class="popover p-0">
        <slot />
      </PopoverContent>
    </PopoverPortal>
  </PopoverRoot>
</template>
