<script setup lang="ts">
import { Plus, X } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Button from './Button.vue'
import IconButton from './IconButton.vue'

type Entries = string[] | Record<string, string>

const model = defineModel<Entries>({ required: true })
const props = defineProps<{ label: string; pairs?: boolean; disabled?: boolean }>()

const { t } = useI18n()

const toRows = (value: Entries): [string, string][] =>
  Array.isArray(value) ? value.map((item) => [item, '']) : Object.entries(value)
const fromRows = (rows: [string, string][]): Entries =>
  props.pairs
    ? Object.fromEntries(rows.filter(([key]) => key))
    : rows.map(([item]) => item).filter(Boolean)

const rows = ref(toRows(model.value))

watch(rows, (value) => (model.value = fromRows(value)), { deep: true })
watch(model, (value) => {
  if (JSON.stringify(value) !== JSON.stringify(fromRows(rows.value))) rows.value = toRows(value)
})
</script>

<template>
  <fieldset :disabled class="space-y-1.5">
    <legend class="mb-1.5 text-[13px] font-medium">{{ label }}</legend>
    <div v-for="(row, index) in rows" :key="index" class="flex items-center gap-1.5">
      <input
        v-model.trim="row[0]"
        class="control font-mono text-xs"
        :aria-label="pairs ? t('form.key') : t('form.value')"
        :placeholder="pairs ? t('form.key') : undefined"
      />
      <input
        v-if="pairs"
        v-model="row[1]"
        class="control font-mono text-xs"
        :aria-label="t('form.value')"
        :placeholder="t('form.value')"
      />
      <IconButton v-if="!disabled" :label="t('form.remove')" @click="rows.splice(index, 1)">
        <X />
      </IconButton>
    </div>
    <Button v-if="!disabled" variant="ghost" size="sm" class="-ml-2" @click="rows.push(['', ''])">
      <Plus />{{ t('form.add') }}
    </Button>
    <p v-else-if="!rows.length" class="text-muted-foreground text-sm">{{ t('form.none') }}</p>
  </fieldset>
</template>
