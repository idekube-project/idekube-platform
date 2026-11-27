<script setup lang="ts">
import { computed } from 'vue'
import { statusText } from '@/i18n/errors'

// What a reconciled resource's status says: why it cannot be got where it
// should be, or what its worker said of it. A block stands on its own, e.g.
// in a drawer; otherwise it is a line under the phase.
const props = defineProps<{
  resource: { phase: string; status_code?: string; status_message: string }
  block?: boolean
}>()

const text = computed(() => statusText(props.resource))
const tone = computed(() => {
  if (props.resource.phase === 'failed') return 'danger'
  return props.resource.status_code || props.block ? 'warn' : 'muted'
})
</script>

<template>
  <p
    v-if="text"
    :title="block ? undefined : text"
    :class="[
      block ? 'rounded-lg p-3 break-words' : 'mt-1 max-w-72 truncate text-xs',
      {
        danger: block ? 'bg-destructive/10 text-destructive' : 'text-destructive',
        warn: block ? 'bg-warning/10 text-warning' : 'text-warning',
        muted: 'text-muted-foreground',
      }[tone],
    ]"
  >
    {{ text }}
  </p>
</template>
