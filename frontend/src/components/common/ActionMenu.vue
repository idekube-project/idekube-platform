<script setup lang="ts">
import { Check } from 'lucide-vue-next'
import type { Component } from 'vue'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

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

<!-- A menu of actions that opens from what the default slot holds. -->
<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child><slot /></DropdownMenuTrigger>
    <DropdownMenuContent :align="align ?? 'end'" class="min-w-40">
      <DropdownMenuItem
        v-for="item in items"
        :key="item.label"
        :disabled="item.disabled"
        :variant="item.danger ? 'destructive' : 'default'"
        @select="item.select"
      >
        <component :is="item.icon" v-if="item.icon" aria-hidden="true" />
        <span class="flex-1">{{ item.label }}</span>
        <Check v-if="item.checked" class="text-primary" aria-hidden="true" />
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
