<script setup lang="ts">
import { computed, ref, useId, watchEffect } from 'vue'
import { Input } from '@/components/ui/input'
import { violation, type Rule } from '@/lib/rules'

// A text input that says, as one types, what is wrong with its value under
// the API's rule; the form it is in does not submit until it is right.
defineOptions({ inheritAttrs: false })
const props = defineProps<{ rule: Rule }>()
const model = defineModel<string | null | undefined>()

const id = useId()
const input = ref<InstanceType<typeof Input>>()
const wrong = computed(() => violation(model.value, props.rule))
watchEffect(() => {
  const element = input.value?.$el as HTMLInputElement | undefined
  element?.setCustomValidity(wrong.value ?? '')
})
</script>

<template>
  <Input
    ref="input"
    v-bind="$attrs"
    :model-value="model"
    :maxlength="rule.maxLength"
    :aria-invalid="wrong ? true : undefined"
    :aria-describedby="wrong ? id : undefined"
    @update:model-value="model = $event as string"
  />
  <p v-if="wrong" :id class="text-destructive text-sm" role="alert">{{ wrong }}</p>
</template>
