<script setup lang="ts">
import { ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const model = defineModel<unknown>({ required: true })
defineProps<{ rows?: number }>()

const { t } = useI18n()
const format = (value: unknown) => JSON.stringify(value, null, 2)
const text = ref(format(model.value))
const area = useTemplateRef('area')

function parse(): unknown {
  try {
    return JSON.parse(text.value)
  } catch {
    return undefined
  }
}

watch(text, () => {
  const value = parse()
  area.value?.setCustomValidity(value === undefined ? t('form.invalidJson') : '')
  if (value !== undefined) model.value = value
})
watch(model, (value) => {
  if (format(value) !== format(parse())) text.value = format(value)
})
</script>

<template>
  <textarea
    ref="area"
    v-model="text"
    :rows="rows ?? 6"
    spellcheck="false"
    class="border-input focus-visible:border-ring focus-visible:ring-ring/50 invalid:border-destructive dark:bg-input/30 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs leading-5 shadow-xs outline-none focus-visible:ring-3"
  />
</template>
