<script setup lang="ts">
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

defineOptions({ inheritAttrs: false })
defineProps<{ label: string; loading?: boolean; disabled?: boolean; blocked?: string }>()
</script>

<!-- A button that shows only an icon: its label is its name and its tooltip. -->
<template>
  <Tooltip>
    <TooltipTrigger as-child>
      <Button
        v-bind="$attrs"
        variant="ghost"
        size="icon-sm"
        class="text-muted-foreground hover:text-foreground"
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
    <TooltipContent>{{ blocked ?? label }}</TooltipContent>
  </Tooltip>
</template>
