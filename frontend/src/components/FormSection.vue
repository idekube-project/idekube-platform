<script setup lang="ts">
defineProps<{ title: string; hint?: string }>()
</script>

<template>
  <section class="border-border bg-card rounded-xl border p-5">
    <h3 class="font-semibold">{{ title }}</h3>
    <p v-if="hint" class="text-muted-foreground mt-1">{{ hint }}</p>
    <div class="mt-4 space-y-4"><slot /></div>
  </section>
</template>
