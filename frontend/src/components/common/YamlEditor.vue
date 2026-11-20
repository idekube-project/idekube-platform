<script setup lang="ts">
import { computed, ref, useTemplateRef, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { parse, stringify, YAMLParseError } from 'yaml'
import type { Schemas } from '@/api/client'
import CodeEditor from '@/components/code/CodeEditor.vue'

const model = defineModel<unknown>({ required: true })
defineProps<{ label: string; readonly?: boolean }>()

const { t } = useI18n()
const format = (value: unknown) => (value === undefined ? '' : stringify(value))
const text = ref(format(model.value))
const problem = ref<Schemas['Problem']>()

watch(text, (value) => {
  try {
    model.value = parse(value)
    problem.value = undefined
  } catch (error) {
    const at = error instanceof YAMLParseError ? error.linePos?.[0] : undefined
    problem.value = {
      path: '',
      severity: 'error',
      message: error instanceof Error ? error.message.split('\n')[0]! : String(error),
      line: at?.line ?? 0,
      column: at?.col ?? 0,
    }
  }
})
watch(model, (value) => {
  if (!problem.value && JSON.stringify(value) !== JSON.stringify(parse(text.value)))
    text.value = format(value)
})

// Text that does not parse holds the form back, as an invalid field does.
const guard = useTemplateRef('guard')
watchEffect(() => guard.value?.setCustomValidity(problem.value ? t('form.invalidYaml') : ''))
const problems = computed(() => (problem.value ? [problem.value] : []))
</script>

<template>
  <div class="relative">
    <CodeEditor v-model="text" :label :problems :readonly />
    <input ref="guard" class="sr-only" tabindex="-1" aria-hidden="true" />
  </div>
</template>
