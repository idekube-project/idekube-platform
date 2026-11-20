<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { resources, type Spec } from '@/lib/templates'

defineProps<{ spec: Spec }>()
const { t, locale } = useI18n()
</script>

<template>
  <div class="space-y-1.5">
    <p class="text-muted-foreground truncate font-mono text-xs" :title="spec.image">
      {{ spec.image }}
    </p>
    <p class="text-muted-foreground text-xs tabular-nums">{{ resources(spec, t, locale) }}</p>
    <p v-if="spec.endpoints.length || spec.tags.length" class="flex flex-wrap gap-1 pt-0.5">
      <Badge v-for="endpoint in spec.endpoints" :key="endpoint.path" variant="soft">{{
        endpoint.name
      }}</Badge>
      <Badge v-for="tag in spec.tags" :key="tag" variant="muted">#{{ tag }}</Badge>
    </p>
  </div>
</template>
