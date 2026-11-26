<script setup lang="ts">
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

const model = defineModel<string>({ required: true })
defineProps<{ tabs: { value: string; label: string }[]; label: string }>()
</script>

<!-- Panels of one place, a tab each; a panel is the slot named by its value. -->
<template>
  <Tabs v-model="model" class="min-w-0 gap-4">
    <TabsList :aria-label="label">
      <TabsTrigger v-for="tab in tabs" :key="tab.value" :value="tab.value">
        {{ tab.label }}
      </TabsTrigger>
    </TabsList>
    <TabsContent v-for="tab in tabs" :key="tab.value" :value="tab.value" class="min-w-0">
      <slot :name="tab.value" />
    </TabsContent>
  </Tabs>
</template>
