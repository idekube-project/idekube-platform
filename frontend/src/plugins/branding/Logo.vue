<script setup lang="ts">
import { SquareTerminal } from 'lucide-vue-next'
import { computed } from 'vue'
import { useModules } from '@/composables/modules'
import type { Brand } from './brand'

defineProps<{ size: 'sm' | 'lg' }>()
const { told } = useModules()
const logo = computed(() => told<Brand>('branding')?.logo)
</script>

<template>
  <img
    v-if="logo"
    :src="logo"
    alt=""
    :class="size === 'lg' ? 'size-10 rounded-xl' : 'size-8 rounded-lg'"
    class="aspect-square shrink-0 object-contain"
  />
  <span
    v-else
    class="bg-primary text-primary-foreground flex aspect-square shrink-0 items-center justify-center"
    :class="size === 'lg' ? 'size-10 rounded-xl' : 'size-8 rounded-lg'"
  >
    <SquareTerminal :class="size === 'lg' ? 'size-5' : 'size-4'" aria-hidden="true" />
  </span>
</template>
