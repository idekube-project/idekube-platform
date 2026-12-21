<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { diagnosticText } from '@/i18n/errors'

defineProps<{ title: string; error: unknown }>()
defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>

<template>
  <div role="alert" class="bg-destructive/10 text-destructive space-y-2 rounded-lg p-3">
    <p class="font-medium">{{ title }}</p>
    <p class="text-xs break-words whitespace-pre-line">{{ diagnosticText(error) }}</p>
    <Button type="button" variant="outline" size="sm" @click="$emit('retry')">{{
      t('common.retry')
    }}</Button>
  </div>
</template>
