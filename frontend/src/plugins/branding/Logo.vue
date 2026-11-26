<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BrandMark from '@/components/BrandMark.vue'
import { useModules } from '@/composables/modules'
import type { Brand } from './brand'

defineProps<{ size: 'sm' | 'lg' }>()
const { told } = useModules()
const logo = computed(() => told<Brand>('branding')?.logo)
const broken = ref(false)
watch(logo, () => (broken.value = false))
</script>

<template>
  <img
    v-if="logo && !broken"
    :src="logo"
    alt=""
    :width="size === 'lg' ? 40 : 32"
    :height="size === 'lg' ? 40 : 32"
    decoding="async"
    :class="size === 'lg' ? 'size-10 rounded-xl' : 'size-8 rounded-lg'"
    class="aspect-square shrink-0 object-contain"
    @error="broken = true"
  />
  <BrandMark v-else :class="size === 'lg' ? 'size-10' : 'size-8'" />
</template>
