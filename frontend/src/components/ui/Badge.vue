<script setup lang="ts">
defineProps<{ tone?: 'neutral' | 'brand' | 'info' | 'warn' | 'danger' }>()

const tones = {
  neutral: 'bg-raised text-muted',
  brand: 'bg-brand-soft text-brand-text',
  info: 'bg-info-soft text-info-text',
  warn: 'bg-warn-soft text-warn-text',
  danger: 'bg-danger-soft text-danger-text',
}
</script>

<template>
  <span
    class="inline-flex h-5.5 items-center gap-1.5 rounded-full px-2 text-xs font-medium whitespace-nowrap"
    :class="tones[tone ?? 'neutral']"
  >
    <slot />
  </span>
</template>
