<script setup lang="ts">
import { refDebounced } from '@vueuse/core'
import { Search } from 'lucide-vue-next'
import { ref, watch } from 'vue'

const model = defineModel<string>({ required: true })
defineProps<{ placeholder: string }>()

const text = ref(model.value)
const debounced = refDebounced(text, 300)
watch(debounced, (value) => (model.value = value.trim()))
watch(model, (value) => value !== text.value.trim() && (text.value = value))
</script>

<template>
  <span class="relative block w-full sm:w-64">
    <Search
      class="text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2"
      aria-hidden="true"
    />
    <input
      v-model="text"
      type="search"
      :placeholder
      :aria-label="placeholder"
      class="control pl-9"
    />
  </span>
</template>
