<script setup lang="ts">
import { TriangleAlert } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { resources, rootTasksOf, type Spec } from '@/lib/templates'

const props = defineProps<{ spec: Spec }>()
const { t, locale } = useI18n()
const rootTasks = computed(() => rootTasksOf(props.spec))
</script>

<template>
  <div class="space-y-1.5">
    <p class="text-muted-foreground truncate font-mono text-xs" :title="spec.image">
      {{ spec.image }}
    </p>
    <p class="text-muted-foreground text-xs tabular-nums">{{ resources(spec, t, locale) }}</p>
    <p
      v-if="spec.endpoints.length || spec.tags.length || spec.tasks.length"
      class="flex flex-wrap gap-1 pt-0.5"
    >
      <Badge v-for="endpoint in spec.endpoints" :key="endpoint.path" variant="soft">{{
        endpoint.name
      }}</Badge>
      <Badge v-if="spec.tasks.length" variant="muted">{{
        t('template.tasks.count', { count: spec.tasks.length }, spec.tasks.length)
      }}</Badge>
      <Badge v-if="rootTasks.length" variant="warning" :title="rootTasks.join(', ')">
        <TriangleAlert class="size-3" aria-hidden="true" />
        {{
          t('template.tasks.rootBadge', { count: rootTasks.length, names: rootTasks.join(', ') })
        }}
      </Badge>
      <Badge v-for="tag in spec.tags" :key="tag" variant="muted">#{{ tag }}</Badge>
    </p>
  </div>
</template>
