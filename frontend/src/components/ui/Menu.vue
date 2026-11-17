<script setup lang="ts">
import { Check } from 'lucide-vue-next'
import {
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuRoot,
  DropdownMenuTrigger,
} from 'reka-ui'
import type { Component } from 'vue'

export interface MenuItem {
  label: string
  icon?: Component
  danger?: boolean
  checked?: boolean
  disabled?: boolean
  select: () => void
}

defineProps<{ items: MenuItem[]; align?: 'start' | 'end' }>()
</script>

<template>
  <DropdownMenuRoot>
    <DropdownMenuTrigger as-child><slot /></DropdownMenuTrigger>
    <DropdownMenuPortal>
      <DropdownMenuContent :align="align ?? 'end'" :side-offset="4" class="popover min-w-40">
        <DropdownMenuItem
          v-for="item in items"
          :key="item.label"
          :disabled="item.disabled"
          class="popover-item"
          :class="item.danger && 'text-danger-text'"
          @select="item.select"
        >
          <component :is="item.icon" v-if="item.icon" class="size-4" aria-hidden="true" />
          <span class="flex-1">{{ item.label }}</span>
          <Check v-if="item.checked" class="text-brand-text size-4" aria-hidden="true" />
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenuPortal>
  </DropdownMenuRoot>
</template>
