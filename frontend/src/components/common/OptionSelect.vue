<script setup lang="ts">
import { computed, type HTMLAttributes } from 'vue'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

// Attributes such as aria-label belong on the trigger; the root renders no element.
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ required: true })
const props = defineProps<{
  options: { value: string; label: string; disabled?: boolean }[]
  placeholder?: string
  disabled?: boolean
  class?: HTMLAttributes['class']
}>()

// Reka reserves the empty string for "no selection", but '' is our "any" option.
const ANY = '\u0000'
const inner = computed({
  get: () => model.value || ANY,
  set: (value) => (model.value = value === ANY ? '' : value),
})
</script>

<!-- A select of a list of options, the common case of shadcn's Select. -->
<template>
  <Select v-model="inner" :disabled>
    <SelectTrigger v-bind="$attrs" :class="cn('w-full', props.class)">
      <SelectValue :placeholder />
    </SelectTrigger>
    <SelectContent>
      <SelectItem
        v-for="option in options"
        :key="option.value"
        :value="option.value || ANY"
        :disabled="option.disabled"
      >
        {{ option.label }}
      </SelectItem>
    </SelectContent>
  </Select>
</template>
