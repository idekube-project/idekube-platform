<script setup lang="ts">
defineProps<{ tone?: 'neutral' | 'brand' | 'info' | 'warn' | 'danger' }>()

const tones = {
  neutral: 'bg-muted text-muted-foreground',
  brand: 'bg-primary/10 text-primary',
  info: 'bg-info/10 text-info',
  warn: 'bg-warning/10 text-warning',
  danger: 'bg-destructive/10 text-destructive',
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
