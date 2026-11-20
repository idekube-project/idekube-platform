<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { phaseTone, TRANSITIONAL } from '@/lib/phase'

const props = defineProps<{ phase: string }>()
const { t, te } = useI18n()

const label = computed(() => (te(`phase.${props.phase}`) ? t(`phase.${props.phase}`) : props.phase))
</script>

<template>
  <Badge :variant="phaseTone(phase)">
    <span
      class="size-1.5 rounded-full bg-current"
      :class="TRANSITIONAL.has(phase) && 'animate-pulse'"
      aria-hidden="true"
    />
    {{ label }}
  </Badge>
</template>
