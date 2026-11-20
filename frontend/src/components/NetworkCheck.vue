<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import Badge from '@/components/ui/Badge.vue'
import { relativeTime } from '@/lib/format'

defineProps<{ check?: Schemas['NetworkCheck'] }>()
const { t, locale } = useI18n()
const tones = { enforced: 'brand', unenforced: 'warn', unknown: 'neutral' } as const
</script>

<template>
  <span v-if="!check" class="text-muted-foreground">{{ t('worker.networkCheck.none') }}</span>
  <span v-else class="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
    <Badge :tone="tones[check.state]">{{ t(`worker.networkCheck.${check.state}`) }}</Badge>
    <span class="text-muted-foreground text-xs">{{ relativeTime(check.checked_at, locale) }}</span>
    <span v-if="check.message" class="text-muted-foreground text-xs">{{ check.message }}</span>
  </span>
</template>
