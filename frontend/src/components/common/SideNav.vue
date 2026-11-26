<script setup lang="ts">
import { computed, type Component } from 'vue'
import { Button } from '@/components/ui/button'
import OptionSelect from './OptionSelect.vue'

interface Item {
  value: string
  label: string
  icon?: Component
}
const model = defineModel<string>({ required: true })
const props = defineProps<{
  label: string
  // Ungrouped items, or items under the labels of their groups.
  items?: Item[]
  groups?: { label: string; items: Item[] }[]
}>()

const sections = computed(() => props.groups ?? [{ label: '', items: props.items ?? [] }])
const all = computed(() => sections.value.flatMap(({ items }) => items))
</script>

<!-- The parts of a page, listed beside it; a select on a phone. -->
<template>
  <OptionSelect v-model="model" :options="all" :aria-label="label" class="md:hidden" />
  <nav class="hidden space-y-4 md:block" :aria-label="label">
    <div v-for="section in sections" :key="section.label" class="space-y-0.5">
      <p v-if="section.label" class="text-muted-foreground px-3 pb-1 text-xs font-medium">
        {{ section.label }}
      </p>
      <Button
        v-for="item in section.items"
        :key="item.value"
        variant="ghost"
        class="w-full justify-start font-normal"
        :class="
          item.value === model &&
          'bg-primary/10 text-primary hover:bg-primary/10 hover:text-primary font-medium'
        "
        :aria-current="item.value === model ? 'page' : undefined"
        @click="model = item.value"
      >
        <component :is="item.icon" v-if="item.icon" aria-hidden="true" />
        {{ item.label }}
      </Button>
    </div>
  </nav>
</template>
