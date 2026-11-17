<script setup lang="ts">
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from 'reka-ui'

const model = defineModel<string>({ required: true })
defineProps<{ tabs: { value: string; label: string }[]; label: string }>()
</script>

<template>
  <TabsRoot v-model="model">
    <TabsList class="border-line mb-4 flex gap-4 border-b" :aria-label="label">
      <TabsTrigger
        v-for="tab in tabs"
        :key="tab.value"
        :value="tab.value"
        class="text-muted data-[state=active]:border-brand data-[state=active]:text-fg -mb-px border-b-2 border-transparent pb-2 font-medium"
      >
        {{ tab.label }}
      </TabsTrigger>
    </TabsList>
    <TabsContent v-for="tab in tabs" :key="tab.value" :value="tab.value">
      <slot :name="tab.value" />
    </TabsContent>
  </TabsRoot>
</template>
