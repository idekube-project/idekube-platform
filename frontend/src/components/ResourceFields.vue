<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import { cores, gbToMb, mbToGb } from '@/lib/format'

export type ResourceKey =
  'workspaces' | 'cpu_m' | 'memory_mb' | 'shm_mb' | 'gpu' | 'storage_mb' | 'bandwidth_mbps'
export type ResourceValues = Partial<Record<ResourceKey, number | null>>

const model = defineModel<ResourceValues>({ required: true })
const props = defineProps<{
  keys: ResourceKey[]
  max?: ResourceValues
  min?: ResourceValues
  labels?: Partial<Record<ResourceKey, string>>
  // Each may be left empty, which the placeholder says what it means.
  optional?: string
}>()

const { t, locale } = useI18n()

const shapes = {
  workspaces: { step: 1, floor: 0, show: (v: number) => v, read: (v: number) => v, unit: '' },
  cpu_m: {
    step: 'any',
    floor: 0,
    show: (v: number) => v / 1000,
    read: (v: number) => Math.round(v * 1000),
    unit: 'vCPU',
  },
  memory_mb: { step: 'any', floor: 0, show: mbToGb, read: gbToMb, unit: 'GiB' },
  shm_mb: { step: 'any', floor: 0, show: mbToGb, read: gbToMb, unit: 'GiB' },
  gpu: { step: 1, floor: 0, show: (v: number) => v, read: (v: number) => v, unit: '' },
  storage_mb: { step: 'any', floor: 0, show: mbToGb, read: gbToMb, unit: 'GiB' },
  bandwidth_mbps: {
    step: 1,
    floor: 0,
    show: (v: number) => v,
    read: (v: number) => v,
    unit: 'Mbit/s',
  },
}

const display = (key: ResourceKey, value: number | null | undefined) =>
  value == null ? null : shapes[key].show(value)

function minAttr(key: ResourceKey) {
  return display(key, props.min?.[key]) ?? shapes[key].floor
}

// Keep HTML5 max >= min even when a team is over-quota so non-growing edits
// and forms with upfront quota warnings never hit impossible min > max inputs.
function maxAttr(key: ResourceKey) {
  const limit = props.max?.[key]
  if (limit == null) return undefined
  const floor = props.min?.[key] ?? shapes[key].floor
  return shapes[key].show(Math.max(floor, limit))
}

function hint(key: ResourceKey, max: number | null | undefined) {
  if (max == null) return undefined
  const clamped = Math.max(0, max)
  const text = key === 'cpu_m' ? cores(clamped, locale.value) : String(shapes[key].show(clamped))
  return t('resources.available', { amount: text })
}
</script>

<template>
  <div class="grid grid-cols-2 gap-4">
    <FormField
      v-for="key in keys"
      :key
      :label="labels?.[key] ?? t(`resources.${key}`)"
      :hint="hint(key, max?.[key])"
    >
      <Input
        type="number"
        :required="!optional"
        :placeholder="optional"
        :model-value="display(key, model[key])"
        :min="minAttr(key)"
        :max="maxAttr(key)"
        :step="shapes[key].step"
        :suffix="shapes[key].unit"
        @update:model-value="
          (value) => (model[key] = typeof value === 'number' ? shapes[key].read(value) : null)
        "
      />
    </FormField>
  </div>
</template>
