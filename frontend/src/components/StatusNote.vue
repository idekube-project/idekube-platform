<script setup lang="ts">
import { computed } from 'vue'
import { stopReasonText } from '@/composables/workspaceActions'
import { statusText } from '@/i18n/errors'

const WARN_REASONS = new Set(['credit', 'volume_lost', 'unschedulable', 'worker_drain'])

// What a reconciled resource's status says: why it cannot be got where it
// should be, what its worker said of it, or why the platform stopped it.
const props = defineProps<{
  resource: { phase: string; status_code?: string; status_message: string; stop_reason?: string }
  block?: boolean
}>()

const stopReason = computed(() =>
  props.resource.phase === 'stopped' && props.resource.stop_reason
    ? stopReasonText(props.resource.stop_reason)
    : '',
)
const text = computed(() => {
  const status = statusText(props.resource)
  if (stopReason.value && status) return `${stopReason.value} ${status}`
  return status || stopReason.value
})
const tone = computed(() => {
  if (props.resource.phase === 'failed') return 'danger'
  if (stopReason.value && WARN_REASONS.has(props.resource.stop_reason ?? '')) return 'warn'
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
