<script setup lang="ts">
import { useClipboard } from '@vueuse/core'
import { Check, Copy } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import IconButton from '@/components/common/IconButton.vue'

const props = defineProps<{ text: string }>()
const { t } = useI18n()
const { copy, copied } = useClipboard({ legacy: true })
</script>

<template>
  <div class="border-border bg-background flex items-start gap-1 rounded-lg border py-1 pr-1 pl-3">
    <pre class="min-w-0 flex-1 overflow-x-auto py-1.5 font-mono text-xs leading-5">{{ text }}</pre>
    <IconButton :label="copied ? t('common.copied') : t('common.copy')" @click="copy(props.text)">
      <Check v-if="copied" class="text-primary" /><Copy v-else />
    </IconButton>
  </div>
</template>
