<script setup lang="ts">
import { useTemplateRef } from 'vue'
import type { Schemas } from '@/api/client'
import Turnstile from './Turnstile.vue'

// Provider-dispatching human verification widget; add new providers here.
const token = defineModel<string>({ required: true })
defineProps<{
  provider: Schemas['Meta']['auth']['captcha']['provider']
  siteKey: string
  action: string
}>()
defineEmits<{ failed: [] }>()

const turnstile = useTemplateRef<InstanceType<typeof Turnstile>>('turnstile')

defineExpose({
  reset() {
    token.value = ''
    turnstile.value?.reset()
  },
})
</script>

<template>
  <Turnstile
    v-if="provider === 'turnstile'"
    ref="turnstile"
    v-model="token"
    :site-key="siteKey"
    :action="action"
    @failed="$emit('failed')"
  />
</template>
