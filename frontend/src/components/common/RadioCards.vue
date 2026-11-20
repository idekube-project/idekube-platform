<script setup lang="ts" generic="T extends { id: string }">
import { useId } from 'vue'
import { Field, FieldContent, FieldLabel } from '@/components/ui/field'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'

const model = defineModel<string>()
defineProps<{ options: T[]; label: string }>()
defineSlots<{ default(props: { option: T }): unknown }>()

const id = useId()
</script>

<!-- A choice among cards, as shadcn composes one from a radio group. -->
<template>
  <RadioGroup v-model="model" required :aria-label="label" class="grid gap-3 sm:grid-cols-2">
    <FieldLabel v-for="option in options" :key="option.id" :for="`${id}-${option.id}`">
      <Field orientation="horizontal" class="items-start">
        <FieldContent class="min-w-0"><slot :option /></FieldContent>
        <RadioGroupItem :id="`${id}-${option.id}`" :value="option.id" />
      </Field>
    </FieldLabel>
  </RadioGroup>
</template>
