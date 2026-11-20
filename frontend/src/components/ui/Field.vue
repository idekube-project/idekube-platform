<script setup lang="ts">
defineProps<{ label: string; hint?: string }>()
</script>

<template>
  <label class="block">
    <span class="text-foreground mb-1.5 block text-[13px] font-medium">{{ label }}</span>
    <slot />
    <span v-if="hint" class="text-muted-foreground mt-1.5 block text-xs">{{ hint }}</span>
  </label>
</template>
