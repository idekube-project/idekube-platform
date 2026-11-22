<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from '@/components/ui/input-group'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SCALES, scaleOf, type Unit } from '@/lib/units'

// Attributes, an id and a label among them, are the number's.
defineOptions({ inheritAttrs: false })

const model = defineModel<number | null | undefined>()
const props = defineProps<{
  unit: Unit
  // An inherited value, shown while there is none of its own.
  placeholder?: number | null
  minimum?: number
  maximum?: number
  required?: boolean
  disabled?: boolean
  // What the number is, which names its unit for those who hear the page.
  of?: string
}>()

const { t } = useI18n()
const scales = computed(() => SCALES[props.unit])
const scale = ref(scaleOf(props.unit, model.value ?? props.placeholder))
watch(model, (value) => {
  if (value != null && value % scale.value.factor !== 0) scale.value = scaleOf(props.unit, value)
})

const shown = computed(() => (model.value == null ? null : model.value / scale.value.factor))
const per = (value: number | undefined) =>
  value === undefined ? undefined : value / scale.value.factor

function update(value: string | number | null) {
  model.value =
    value === null || value === '' ? null : Math.round(Number(value) * scale.value.factor)
}
// Another scale keeps the number written: 15 minutes become 15 hours.
function choose(name: string) {
  const number = shown.value
  scale.value = scales.value.find((s) => s.name === name)!
  if (number != null) update(number)
}
</script>

<template>
  <InputGroup>
    <InputGroupInput
      v-bind="$attrs"
      type="number"
      step="any"
      :model-value="shown"
      :placeholder="placeholder == null ? undefined : String(per(placeholder))"
      :min="per(minimum)"
      :max="per(maximum)"
      :required
      :disabled
      @update:model-value="update"
    />
    <InputGroupAddon align="inline-end">
      <InputGroupText v-if="scales.length === 1">{{ t(`units.${scale.name}`) }}</InputGroupText>
      <Select
        v-else
        :model-value="scale.name"
        :disabled
        @update:model-value="(v) => choose(String(v))"
      >
        <SelectTrigger
          size="sm"
          class="h-7 border-0 bg-transparent px-2 shadow-none dark:bg-transparent"
          :aria-label="of ? t('units.of', { name: of }) : t('units.label')"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem v-for="s in scales" :key="s.name" :value="s.name">
            {{ t(`units.${s.name}`) }}
          </SelectItem>
        </SelectContent>
      </Select>
    </InputGroupAddon>
  </InputGroup>
</template>
