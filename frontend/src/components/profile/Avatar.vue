<script setup lang="ts">
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'

defineProps<{ name: string; url?: string | null; size?: 'sm' | 'lg' }>()
</script>

<template>
  <Avatar :class="size === 'lg' ? 'size-16 text-xl' : 'size-7 text-xs'">
    <AvatarImage v-if="url" :src="url" alt="" />
    <AvatarFallback class="bg-primary/10 text-primary font-semibold uppercase" aria-hidden="true">
      {{ name.slice(0, 1) }}
    </AvatarFallback>
  </Avatar>
</template>
