<script setup lang="ts">
import { computed } from 'vue'
import BrandMark from '@/components/BrandMark.vue'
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
  <BrandMark v-else :class="size === 'lg' ? 'size-10' : 'size-8'" />
</template>
