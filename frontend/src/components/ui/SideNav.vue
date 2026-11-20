<script setup lang="ts">
const model = defineModel<string>({ required: true })
defineProps<{ items: { value: string; label: string }[]; label: string }>()
</script>

<template>
  <nav class="flex gap-1 overflow-x-auto md:flex-col" :aria-label="label">
    <button
      v-for="item in items"
      :key="item.value"
      type="button"
      class="h-9 shrink-0 rounded-md px-3 text-left whitespace-nowrap"
      :class="
        item.value === model
          ? 'bg-primary/10 text-primary font-medium'
          : 'text-muted-foreground hover:bg-accent hover:text-foreground'
      "
      :aria-current="item.value === model ? 'page' : undefined"
      @click="model = item.value"
    >
      {{ item.label }}
    </button>
  </nav>
</template>
