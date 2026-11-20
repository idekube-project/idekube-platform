<script setup lang="ts">
import type { Component } from 'vue'

defineProps<{ icon: Component; title: string; body?: string; tone?: 'danger' }>()
</script>

<template>
  <div class="flex flex-col items-center px-6 py-14 text-center">
    <span
      class="mb-3 flex size-10 items-center justify-center rounded-full"
      :class="
        tone === 'danger' ? 'bg-destructive/10 text-destructive' : 'bg-muted text-muted-foreground'
      "
    >
      <component :is="icon" class="size-5" aria-hidden="true" />
    </span>
    <p class="font-medium">{{ title }}</p>
    <p v-if="body" class="text-muted-foreground mt-1 max-w-sm">{{ body }}</p>
    <div v-if="$slots.default" class="mt-4"><slot /></div>
  </div>
</template>
