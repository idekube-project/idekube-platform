<script setup lang="ts">
import { SquareTerminal } from 'lucide-vue-next'
import { useModules } from '@/composables/modules'
import ModuleSlot from '@/components/ModuleSlot.vue'
import PreferenceMenus from '@/components/PreferenceMenus.vue'

// The card the pages before sign-in show, on what a module puts behind
// them, e.g. a photograph.
defineProps<{ title: string }>()
const { parts } = useModules()
</script>

<template>
  <div class="glow relative isolate flex min-h-dvh flex-col">
    <div
      class="absolute inset-0 -z-10 bg-[image:var(--login-backdrop,none)] bg-cover bg-center"
      aria-hidden="true"
    />
    <header class="flex justify-end p-3"><PreferenceMenus /></header>
    <main class="flex flex-1 items-center justify-center px-4 pb-24">
      <div class="bg-card w-full max-w-sm rounded-2xl border p-8 shadow-xl">
        <ModuleSlot v-if="parts('logo').length" name="logo" size="lg" class="mb-5" />
        <span
          v-else
          class="bg-primary text-primary-foreground mb-5 flex size-10 items-center justify-center rounded-xl"
        >
          <SquareTerminal class="size-5" aria-hidden="true" />
        </span>
        <h1 class="text-xl font-semibold">{{ title }}</h1>
        <slot />
      </div>
    </main>
  </div>
</template>
