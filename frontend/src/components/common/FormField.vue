<script setup lang="ts">
import { computed, onMounted, onUpdated, ref, useId, watch } from 'vue'

const props = defineProps<{
  label: string
  hint?: string
  error?: string
  required?: boolean
  for?: string
}>()

const generatedId = useId()
const errorId = useId()
const hintId = useId()
const body = ref<HTMLElement | null>(null)
const autoId = ref<string>()

const targetId = computed(() => props.for ?? autoId.value)
const describedBy = computed(
  () =>
    [props.error ? errorId : '', props.hint ? hintId : ''].filter(Boolean).join(' ') || undefined,
)

const CONTROL_SELECTOR =
  'input:not([type="hidden"]), textarea, select, button[role="combobox"], button[role="switch"]'
const INTERACTIVE_SELECTOR = 'input:not([type="hidden"]), textarea, select, button'

function syncControl() {
  const el = body.value
  if (!el) return
  if (props.for) {
    autoId.value = undefined
    return
  }
  if (el.querySelector('[role="group"], [role="radiogroup"]')) {
    autoId.value = undefined
    return
  }
  const interactive = el.querySelectorAll(INTERACTIVE_SELECTOR)
  const control = interactive.length === 1 ? el.querySelector<HTMLElement>(CONTROL_SELECTOR) : null
  if (!control) {
    autoId.value = undefined
    return
  }
  if (!control.id) control.id = generatedId
  autoId.value = control.id

  if (props.error) {
    if (control.getAttribute('aria-invalid') !== 'true') {
      control.setAttribute('aria-invalid', 'true')
      control.dataset.fieldInvalid = 'true'
    }
  } else if (control.dataset.fieldInvalid === 'true') {
    control.removeAttribute('aria-invalid')
    delete control.dataset.fieldInvalid
  }
}

onMounted(syncControl)
onUpdated(syncControl)
watch(() => [props.for, props.error, props.hint], syncControl, { flush: 'post' })
</script>

<!-- A labelled control, styled as shadcn's Field without wrapping composite
     slots in a <label> that would hijack nested clicks. -->
<template>
  <div data-slot="field" class="group/field grid w-full gap-1.5">
    <label
      v-if="targetId"
      :for="targetId"
      data-slot="field-label"
      class="text-sm leading-snug font-medium"
    >
      {{ label }}<span v-if="required" class="text-destructive ml-0.5" aria-hidden="true">*</span>
    </label>
    <span v-else data-slot="field-label" class="text-sm leading-snug font-medium">
      {{ label }}<span v-if="required" class="text-destructive ml-0.5" aria-hidden="true">*</span>
    </span>
    <div ref="body" class="flex min-w-0 flex-col gap-1.5">
      <slot
        :id="targetId ?? generatedId"
        :aria-invalid="error ? true : undefined"
        :aria-describedby="describedBy"
      />
    </div>
    <p
      v-if="error"
      :id="errorId"
      data-slot="field-error"
      role="alert"
      class="text-destructive text-sm"
    >
      {{ error }}
    </p>
    <p v-if="hint" :id="hintId" data-slot="field-description" class="text-muted-foreground text-sm">
      {{ hint }}
    </p>
  </div>
</template>
