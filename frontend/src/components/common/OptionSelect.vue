<script setup lang="ts">
import { computed, type HTMLAttributes } from 'vue'
import { useI18n } from 'vue-i18n'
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
  emptyText?: string
  disabled?: boolean
  class?: HTMLAttributes['class']
}>()

const { t } = useI18n()

// Reka reserves the empty string for "no selection", but '' is our "any" option.
const ANY = '\u0000'
const hasAny = computed(() => props.options.some((option) => option.value === ''))
const inner = computed({
  get: () => model.value || (hasAny.value ? ANY : ''),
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
      <template v-if="options.length">
        <SelectItem
          v-for="option in options"
          :key="option.value"
          :value="option.value || ANY"
          :disabled="option.disabled"
        >
          {{ option.label }}
        </SelectItem>
      </template>
      <p v-else class="text-muted-foreground px-2 py-3 text-center text-sm">
        {{ emptyText ?? t('form.noOptionsAvailable') }}
      </p>
    </SelectContent>
  </Select>
</template>
