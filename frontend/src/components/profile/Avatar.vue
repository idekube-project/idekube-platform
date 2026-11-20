<script setup lang="ts">
defineProps<{ name: string; url?: string | null; size?: 'sm' | 'lg' }>()
</script>

<template>
  <img
    v-if="url"
    :src="url"
    alt=""
    class="shrink-0 rounded-full object-cover"
    :class="size === 'lg' ? 'size-16' : 'size-7'"
  />
  <span
    v-else
    class="bg-muted text-muted-foreground flex shrink-0 items-center justify-center rounded-full font-semibold uppercase"
    :class="size === 'lg' ? 'size-16 text-xl' : 'size-7 text-xs'"
    aria-hidden="true"
  >
    {{ name.slice(0, 1) }}
  </span>
</template>
