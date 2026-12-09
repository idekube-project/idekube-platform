<script setup lang="ts">
import { Plus, X } from 'lucide-vue-next'
import { computed, ref, useTemplateRef, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import IconButton from './IconButton.vue'
import OptionSelect from './OptionSelect.vue'

type Value = string | number
type Entries = string[] | Record<string, Value>

const model = defineModel<Entries>({ required: true })
// A list of strings, or with pairs a map; numeric maps hold numbers.
// When keyOptions is supplied for a map, keys are chosen from a dropdown while
// preserving any existing custom/offline keys already present in the map.
const props = defineProps<{
  label: string
  pairs?: boolean
  numeric?: boolean
  disabled?: boolean
  keyOptions?: { value: string; label: string }[]
}>()

const { t } = useI18n()

const toRows = (value: Entries): [string, Value | null][] =>
  Array.isArray(value) ? value.map((item) => [item, '']) : Object.entries(value)

const fromRows = (list: [string, Value | null][]): Entries => {
  if (!props.pairs) return list.map(([item]) => item.trim()).filter(Boolean)
  const result: Record<string, Value> = {}
  for (const [rawKey, rawValue] of list) {
    const key = rawKey.trim()
    if (!key || key in result) continue
    if (props.numeric) {
      if (typeof rawValue !== 'number' || Number.isNaN(rawValue)) continue
      result[key] = rawValue
    } else {
      result[key] = typeof rawValue === 'string' ? rawValue.trim() : (rawValue ?? '')
    }
  }
  return result
}

const rows = ref(toRows(model.value))

watch(rows, (value) => (model.value = fromRows(value)), { deep: true })
watch(model, (value) => {
  if (JSON.stringify(value) !== JSON.stringify(fromRows(rows.value))) rows.value = toRows(value)
})

const duplicateKeys = computed(() => {
  if (!props.pairs) return new Set<string>()
  const seen = new Set<string>()
  const dupes = new Set<string>()
  for (const [rawKey] of rows.value) {
    const key = rawKey.trim()
    if (!key) continue
    if (seen.has(key)) dupes.add(key)
    else seen.add(key)
  }
  return dupes
})

const isDuplicate = (index: number) => {
  if (!props.pairs) return false
  const key = rows.value[index]?.[0].trim() ?? ''
  return key !== '' && duplicateKeys.value.has(key)
}

const fieldset = useTemplateRef<HTMLFieldSetElement>('fieldset')
watchEffect(
  () => {
    const el = fieldset.value
    const dupes = duplicateKeys.value
    const currentRows = rows.value
    if (!el || useKeySelect.value) return
    const keyInputs = el.querySelectorAll<HTMLInputElement>('input[data-entry-key]')
    keyInputs.forEach((input, index) => {
      const key = currentRows[index]?.[0].trim() ?? ''
      input.setCustomValidity(
        props.pairs && key !== '' && dupes.has(key) ? t('form.duplicateKey') : '',
      )
    })
  },
  { flush: 'post' },
)

const useKeySelect = computed(() => Boolean(props.pairs && props.keyOptions?.length))
const unusedKeyOptions = computed(() => {
  if (!useKeySelect.value) return []
  const used = new Set(rows.value.map(([key]) => key).filter(Boolean))
  return (props.keyOptions ?? []).filter((opt) => !used.has(opt.value))
})
const canAdd = computed(() => !useKeySelect.value || unusedKeyOptions.value.length > 0)

function keyOptionsFor(rowIndex: number) {
  const current = rows.value[rowIndex]?.[0] ?? ''
  const taken = new Set(
    rows.value
      .filter((_, i) => i !== rowIndex)
      .map(([key]) => key)
      .filter(Boolean),
  )
  const list = (props.keyOptions ?? []).map((opt) => ({
    ...opt,
    disabled: taken.has(opt.value),
  }))
  if (current && !list.some((opt) => opt.value === current)) {
    list.unshift({ value: current, label: current, disabled: false })
  }
  return list
}

function add() {
  const nextKey = useKeySelect.value ? (unusedKeyOptions.value[0]?.value ?? '') : ''
  rows.value.push([nextKey, props.numeric ? null : ''])
}
</script>

<template>
  <fieldset ref="fieldset" :disabled class="space-y-2" :aria-label="label">
    <div v-for="(row, index) in rows" :key="index" class="space-y-1">
      <div class="flex items-center gap-2">
        <OptionSelect
          v-if="useKeySelect"
          :model-value="row[0]"
          :options="keyOptionsFor(index)"
          :disabled
          :aria-label="t('form.key')"
          :placeholder="t('form.key')"
          class="text-xs"
          @update:model-value="(value) => (row[0] = value)"
        />
        <Input
          v-else
          data-entry-key
          :model-value="row[0]"
          :aria-invalid="isDuplicate(index) || undefined"
          class="font-mono text-xs"
          :aria-label="pairs ? t('form.key') : t('form.value')"
          :placeholder="pairs ? t('form.key') : undefined"
          @update:model-value="(value) => (row[0] = String(value ?? ''))"
          @blur="row[0] = row[0].trim()"
        />
        <Input
          v-if="pairs"
          v-model="row[1]"
          :type="numeric ? 'number' : 'text'"
          :step="numeric ? 'any' : undefined"
          :required="numeric"
          class="font-mono text-xs"
          :aria-label="t('form.value')"
          :placeholder="t('form.value')"
          @blur="!numeric && typeof row[1] === 'string' && (row[1] = row[1].trim())"
        />
        <IconButton v-if="!disabled" :label="t('form.remove')" @click="rows.splice(index, 1)">
          <X />
        </IconButton>
      </div>
      <p v-if="isDuplicate(index)" role="alert" class="text-destructive text-xs">
        {{ t('form.duplicateKey') }}
      </p>
    </div>
    <Button v-if="!disabled && canAdd" variant="outline" size="sm" @click="add">
      <Plus />{{ t('form.add') }}
    </Button>
    <p v-else-if="disabled && !rows.length" class="text-muted-foreground text-sm">
      {{ t('form.none') }}
    </p>
  </fieldset>
</template>
