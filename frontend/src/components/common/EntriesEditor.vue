<script setup lang="ts">
import { Plus, X } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import IconButton from './IconButton.vue'

type Value = string | number
type Entries = string[] | Record<string, Value>

const model = defineModel<Entries>({ required: true })
// A list of strings, or with pairs a map; numeric maps hold numbers.
const props = defineProps<{
  label: string
  pairs?: boolean
  numeric?: boolean
  disabled?: boolean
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
</script>

<template>
  <fieldset :disabled class="space-y-2" :aria-label="label">
    <div v-for="(row, index) in rows" :key="index" class="flex items-center gap-2">
      <Input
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
    <Button
      v-if="!disabled"
      variant="outline"
      size="sm"
      @click="rows.push(['', numeric ? null : ''])"
    >
      <Plus />{{ t('form.add') }}
    </Button>
    <p v-else-if="!rows.length" class="text-muted-foreground text-sm">{{ t('form.none') }}</p>
  </fieldset>
</template>
