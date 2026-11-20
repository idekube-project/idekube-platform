<script setup lang="ts">
import { refDebounced } from '@vueuse/core'
import { Search } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'

const model = defineModel<string>({ required: true })
defineProps<{ placeholder: string }>()

const text = ref(model.value)
const debounced = refDebounced(text, 300)
watch(debounced, (value) => (model.value = value.trim()))
watch(model, (value) => value !== text.value.trim() && (text.value = value))
</script>

<template>
  <InputGroup class="w-full sm:w-64">
    <InputGroupInput v-model="text" type="search" :placeholder :aria-label="placeholder" />
    <InputGroupAddon><Search aria-hidden="true" /></InputGroupAddon>
  </InputGroup>
</template>
