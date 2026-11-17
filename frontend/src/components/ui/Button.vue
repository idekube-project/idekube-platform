<script setup lang="ts">
import { LoaderCircle } from 'lucide-vue-next'
import { Primitive } from 'reka-ui'
import type { Component } from 'vue'

const {
  as = 'button',
  variant = 'secondary',
  size = 'md',
  type = 'button',
  loading = false,
  disabled = false,
} = defineProps<{
  as?: string | Component
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger' | 'link'
  size?: 'sm' | 'md' | 'icon' | 'text'
  type?: 'button' | 'submit'
  loading?: boolean
  disabled?: boolean
}>()

const variants = {
  primary: 'bg-brand text-brand-fg hover:bg-brand-hover font-medium',
  secondary: 'border border-line-strong bg-surface text-fg hover:bg-raised',
  ghost: 'text-muted hover:bg-raised hover:text-fg',
  danger: 'bg-danger text-danger-fg hover:bg-danger-hover font-medium',
  link: 'font-medium hover:underline',
}
const sizes = {
  sm: 'h-8 px-2.5 gap-1.5',
  md: 'h-9 px-3.5 gap-2',
  icon: 'size-8 shrink-0',
  text: '',
}
</script>

<template>
  <Primitive
    :as
    :type="as === 'button' ? type : undefined"
    :disabled="as === 'button' ? disabled || loading : undefined"
    class="inline-flex items-center justify-center rounded-md text-sm whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0"
    :class="[variants[variant], sizes[size]]"
  >
    <LoaderCircle v-if="loading" class="animate-spin" aria-hidden="true" />
    <slot />
  </Primitive>
</template>
