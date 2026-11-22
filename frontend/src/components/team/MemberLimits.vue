<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Button } from '@/components/ui/button'

// Limits of what a member of a team makes, each empty for none: the team's
// default for its members, or one member's own.
type Limits = Schemas['Limits']
const KEYS = ['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu'] as const

const props = defineProps<{ limits: Limits | null | undefined; loading: boolean; reset?: string }>()
const emit = defineEmits<{ save: [limits: Limits | null] }>()
const { t } = useI18n()

const values = ref<ResourceValues>({})
watch(
  () => props.limits,
  (limits) => (values.value = { ...(limits ?? {}) }),
  { immediate: true },
)
function save() {
  const limits: Limits = {}
  for (const key of KEYS) {
    const value = values.value[key]
    if (typeof value === 'number') limits[key] = value
  }
  emit('save', Object.keys(limits).length ? limits : null)
}
</script>

<template>
  <form class="space-y-4" @submit.prevent="save">
    <ResourceFields v-model="values" :keys="[...KEYS]" :optional="t('team.noLimit')" />
    <div class="flex gap-2">
      <Button type="submit" :loading>{{ t('common.save') }}</Button>
      <Button v-if="reset && limits" variant="outline" @click="emit('save', null)">{{
        reset
      }}</Button>
    </div>
  </form>
</template>
