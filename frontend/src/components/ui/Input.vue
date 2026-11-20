<script setup lang="ts">
defineOptions({ inheritAttrs: false })
const model = defineModel<string | number | null>()
const { type = 'text' } = defineProps<{ type?: string; suffix?: string }>()

function update(event: Event) {
  const { value } = event.target as HTMLInputElement
  model.value = type !== 'number' ? value : value === '' ? null : Number(value)
}
</script>

<template>
  <span class="relative block">
    <input
      v-bind="$attrs"
      :type
      :value="model ?? ''"
      class="control"
      :class="suffix && 'pr-14'"
      @input="update"
    />
    <span
      v-if="suffix"
      class="text-muted-foreground pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs"
    >
      {{ suffix }}
    </span>
  </span>
</template>
