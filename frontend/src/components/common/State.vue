<script setup lang="ts">
import type { Component } from 'vue'
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'

defineProps<{ icon: Component; title: string; body?: string; tone?: 'danger' }>()
</script>

<!-- What a place shows when it has nothing to: empty, or failed. -->
<template>
  <Empty>
    <EmptyHeader>
      <EmptyMedia
        variant="icon"
        :class="tone === 'danger' && 'bg-destructive/10 text-destructive'"
        aria-hidden="true"
      >
        <component :is="icon" />
      </EmptyMedia>
      <EmptyTitle>{{ title }}</EmptyTitle>
      <EmptyDescription v-if="body">{{ body }}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent v-if="$slots.default"><slot /></EmptyContent>
  </Empty>
</template>
