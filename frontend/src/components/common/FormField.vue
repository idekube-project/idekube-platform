<script setup lang="ts">
defineProps<{ label: string; hint?: string }>()
</script>

<!-- A labelled control, styled as shadcn's Field; the label holds the
     control, so that it names it without an id. -->
<template>
  <label data-slot="field" class="group/field flex w-full flex-col gap-2">
    <span data-slot="field-label" class="text-sm leading-snug font-medium">{{ label }}</span>
    <slot />
    <span v-if="hint" data-slot="field-description" class="text-muted-foreground text-sm">
      {{ hint }}
    </span>
  </label>
</template>
