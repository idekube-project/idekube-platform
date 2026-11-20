<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ label: string; used: number; limit: number; text: string }>()

const ratio = computed(() => (props.limit ? props.used / props.limit : props.used ? 1 : 0))
const tone = computed(() =>
  ratio.value >= 1 ? 'bg-destructive' : ratio.value >= 0.8 ? 'bg-warning' : 'bg-primary',
)
</script>

<template>
  <div class="min-w-0">
    <div class="flex flex-wrap items-baseline justify-between gap-x-2">
      <span class="text-muted-foreground text-xs">{{ label }}</span>
      <span class="text-xs font-medium tabular-nums">{{ text }}</span>
    </div>
    <div
      role="meter"
      :aria-label="label"
      :aria-valuenow="used"
      aria-valuemin="0"
      :aria-valuemax="limit"
      :aria-valuetext="text"
      class="bg-muted mt-1.5 h-1.5 overflow-hidden rounded-full"
    >
      <div
        class="h-full rounded-full transition-[width]"
        :class="tone"
        :style="{ width: `${Math.min(ratio, 1) * 100}%` }"
      />
    </div>
  </div>
</template>
