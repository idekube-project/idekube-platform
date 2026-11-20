<script setup lang="ts">
import { TooltipContent, TooltipPortal, TooltipRoot, TooltipTrigger } from 'reka-ui'
import Button from './Button.vue'

defineOptions({ inheritAttrs: false })
defineProps<{ label: string; loading?: boolean; disabled?: boolean; blocked?: string }>()
</script>

<template>
  <TooltipRoot>
    <TooltipTrigger as-child>
      <Button
        v-bind="$attrs"
        variant="ghost"
        size="icon"
        :aria-label="blocked ?? label"
        :aria-disabled="blocked ? true : undefined"
        :class="blocked && 'cursor-not-allowed opacity-50'"
        :loading
        :disabled
        @click.capture="blocked && $event.stopImmediatePropagation()"
      >
        <slot v-if="!loading" />
      </Button>
    </TooltipTrigger>
    <TooltipPortal>
      <TooltipContent
        :side-offset="6"
        class="bg-foreground text-background z-60 rounded-md px-2 py-1 text-xs font-medium"
      >
        {{ blocked ?? label }}
      </TooltipContent>
    </TooltipPortal>
  </TooltipRoot>
</template>
