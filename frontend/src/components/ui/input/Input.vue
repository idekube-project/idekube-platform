<script setup lang="ts">
import type { HTMLAttributes } from 'vue'
import { cn } from '@/lib/utils'

defineOptions({ inheritAttrs: false })

const props = defineProps<{
  modelValue?: string | number | null
  type?: string
  suffix?: string
  class?: HTMLAttributes['class']
}>()

const emits = defineEmits<{
  (e: 'update:modelValue', payload: string | number | null): void
}>()

// A number input gives a number, or null when it is empty.
function update(event: Event) {
  const { value } = event.target as HTMLInputElement
  emits('update:modelValue', props.type !== 'number' ? value : value === '' ? null : Number(value))
}
</script>

<template>
  <div
    v-if="suffix"
    data-slot="input-wrapper"
    :class="
      cn(
        'border-input dark:bg-muted flex h-9 w-full min-w-0 items-center rounded-md border bg-transparent shadow-xs transition-[color,box-shadow]',
        'focus-within:border-ring focus-within:ring-ring/50 focus-within:ring-3',
        'has-[input[aria-invalid=true]]:ring-destructive/20 dark:has-[input[aria-invalid=true]]:ring-destructive/40 has-[input[aria-invalid=true]]:border-destructive',
        'has-[input:disabled]:pointer-events-none has-[input:disabled]:cursor-not-allowed has-[input:disabled]:opacity-50',
        props.class,
      )
    "
  >
    <input
      data-slot="input"
      v-bind="$attrs"
      :type="type ?? 'text'"
      :value="modelValue ?? ''"
      class="file:text-foreground placeholder:text-muted-foreground selection:bg-primary selection:text-primary-foreground h-full w-full min-w-0 flex-1 bg-transparent px-3 py-1 text-base outline-none disabled:cursor-not-allowed md:text-sm"
      @input="update"
    />
    <span
      data-slot="input-suffix"
      class="text-muted-foreground border-input flex h-full shrink-0 items-center border-l px-2.5 text-xs select-none"
    >
      {{ suffix }}
    </span>
  </div>
  <input
    v-else
    data-slot="input"
    v-bind="$attrs"
    :type="type ?? 'text'"
    :value="modelValue ?? ''"
    :class="
      cn(
        'file:text-foreground placeholder:text-muted-foreground selection:bg-primary selection:text-primary-foreground dark:bg-muted border-input h-9 w-full min-w-0 rounded-md border bg-transparent px-3 py-1 text-base shadow-xs transition-[color,box-shadow] outline-none file:inline-flex file:h-7 file:border-0 file:bg-transparent file:text-sm file:font-medium disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm',
        'focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-3',
        'aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive',
        props.class,
      )
    "
    @input="update"
  />
</template>
