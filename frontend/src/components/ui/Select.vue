<script setup lang="ts">
import { Check, ChevronDown } from 'lucide-vue-next'
import {
  SelectContent,
  SelectItem,
  SelectItemIndicator,
  SelectItemText,
  SelectPortal,
  SelectRoot,
  SelectTrigger,
  SelectViewport,
} from 'reka-ui'
import { computed } from 'vue'

// Attributes such as aria-label belong on the trigger; the root renders no element.
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ required: true })
const props = defineProps<{
  options: { value: string; label: string }[]
  placeholder?: string
}>()

// Reka reserves the empty string for "no selection", but '' is our "any" option.
const ANY = '\u0000'
const selected = computed(() => props.options.find((option) => option.value === model.value))
const inner = computed({
  get: () => model.value || ANY,
  set: (value) => (model.value = value === ANY ? '' : value),
})
</script>

<template>
  <SelectRoot v-model="inner">
    <SelectTrigger
      v-bind="$attrs"
      class="control flex items-center justify-between gap-2 text-left"
    >
      <span class="truncate" :class="!selected && 'text-muted-foreground'">
        {{ selected?.label ?? placeholder }}
      </span>
      <ChevronDown class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
    </SelectTrigger>
    <SelectPortal>
      <SelectContent
        position="popper"
        :side-offset="4"
        class="popover max-h-72 min-w-(--reka-select-trigger-width)"
      >
        <SelectViewport>
          <SelectItem
            v-for="option in options"
            :key="option.value"
            :value="option.value || ANY"
            class="popover-item justify-between"
          >
            <SelectItemText>{{ option.label }}</SelectItemText>
            <SelectItemIndicator><Check class="text-primary size-4" /></SelectItemIndicator>
          </SelectItem>
        </SelectViewport>
      </SelectContent>
    </SelectPortal>
  </SelectRoot>
</template>
