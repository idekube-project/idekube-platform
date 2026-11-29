<script setup lang="ts">
import { Plus, X } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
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
const fromRows = (rows: [string, Value | null][]): Entries =>
  props.pairs
    ? Object.fromEntries(rows.filter(([key]) => key).map(([key, value]) => [key, value ?? 0]))
    : rows.map(([item]) => item).filter(Boolean)

const rows = ref(toRows(model.value))

watch(rows, (value) => (model.value = fromRows(value)), { deep: true })
watch(model, (value) => {
  if (JSON.stringify(value) !== JSON.stringify(fromRows(rows.value))) rows.value = toRows(value)
})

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
  <fieldset :disabled class="space-y-2" :aria-label="label">
    <div v-for="(row, index) in rows" :key="index" class="flex items-center gap-2">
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
        :model-value="row[0]"
        class="font-mono text-xs"
        :aria-label="pairs ? t('form.key') : t('form.value')"
        :placeholder="pairs ? t('form.key') : undefined"
        @update:model-value="(value) => (row[0] = String(value ?? '').trim())"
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
      />
      <IconButton v-if="!disabled" :label="t('form.remove')" @click="rows.splice(index, 1)">
        <X />
      </IconButton>
    </div>
    <Button v-if="!disabled && canAdd" variant="outline" size="sm" @click="add">
      <Plus />{{ t('form.add') }}
    </Button>
    <p v-else-if="disabled && !rows.length" class="text-muted-foreground text-sm">
      {{ t('form.none') }}
    </p>
  </fieldset>
</template>
