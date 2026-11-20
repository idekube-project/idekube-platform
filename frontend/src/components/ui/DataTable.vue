<script setup lang="ts" generic="T">
import { ChevronLeft, ChevronRight, CircleAlert, SearchX } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { errorText } from '@/i18n/errors'
import Button from './Button.vue'
import Checkbox from './Checkbox.vue'
import IconButton from './IconButton.vue'
import State from './State.vue'

export interface Column {
  key: string
  label: string
  class?: string
}

const props = defineProps<{
  columns: Column[]
  rows: T[] | undefined
  rowKey: (row: T) => string
  rowLabel: (row: T) => string
  total: number
  pageSize: number
  error: unknown
  filtered?: boolean
  selectable?: boolean
  canSelect?: (row: T) => boolean
  clickable?: boolean
}>()
const page = defineModel<number>('page', { required: true })
const selected = defineModel<string[]>('selected', { default: () => [] })
defineEmits<{ open: [row: T]; retry: []; reset: [] }>()
defineSlots<
  { [key: `cell-${string}`]: (props: { row: T }) => unknown } & {
    toolbar?: () => unknown
    selection?: () => unknown
    actions?: (props: { row: T }) => unknown
    empty?: () => unknown
  }
>()

const { t } = useI18n()

const keys = computed(
  () => props.rows?.filter((row) => props.canSelect?.(row) ?? true).map(props.rowKey) ?? [],
)
const pages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
const first = computed(() => (page.value - 1) * props.pageSize + 1)

watch(keys, (visible) => {
  const kept = selected.value.filter((key) => visible.includes(key))
  if (kept.length !== selected.value.length) selected.value = kept
})
watch(pages, (count) => {
  if (props.rows && page.value > count) page.value = count
})

const allSelected = computed({
  get: () =>
    selected.value.length === 0
      ? false
      : selected.value.length === keys.value.length || 'indeterminate',
  set: (value) => (selected.value = value === true ? keys.value : []),
})

function toggle(key: string, checked: boolean) {
  selected.value = checked ? [...selected.value, key] : selected.value.filter((k) => k !== key)
}
</script>

<template>
  <section class="border-border bg-card overflow-hidden rounded-xl border">
    <div
      v-if="selected.length"
      class="bg-primary/10 flex min-h-14 flex-wrap items-center gap-2 px-4 py-2.5"
      role="region"
      :aria-label="t('table.selection')"
    >
      <span class="mr-2 font-medium" aria-live="polite">
        {{ t('table.selected', selected.length) }}
      </span>
      <slot name="selection" />
      <Button variant="ghost" size="sm" class="ml-auto" @click="selected = []">
        {{ t('table.clear') }}
      </Button>
    </div>
    <div v-else-if="$slots.toolbar" class="flex min-h-14 flex-wrap items-center gap-2 px-4 py-2.5">
      <slot name="toolbar" />
    </div>

    <State
      v-if="error && !rows"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    >
      <Button @click="$emit('retry')">{{ t('common.retry') }}</Button>
    </State>
    <State
      v-else-if="rows?.length === 0 && filtered"
      :icon="SearchX"
      :title="t('table.noMatches')"
      :body="t('table.noMatchesHint')"
    >
      <Button @click="$emit('reset')">{{ t('table.clearFilters') }}</Button>
    </State>
    <slot v-else-if="rows?.length === 0" name="empty" />
    <div v-else class="border-border overflow-x-auto border-t">
      <table class="w-full text-left">
        <thead>
          <tr class="text-muted-foreground border-border border-b text-xs">
            <th v-if="selectable" class="w-10 py-2.5 pl-4">
              <Checkbox v-model="allSelected" :aria-label="t('table.selectAll')" />
            </th>
            <th
              v-for="column in columns"
              :key="column.key"
              scope="col"
              class="px-4 py-2.5 font-medium whitespace-nowrap"
              :class="column.class"
            >
              {{ column.label }}
            </th>
            <th v-if="$slots.actions" class="w-px">
              <span class="sr-only">{{ t('table.actions') }}</span>
            </th>
          </tr>
        </thead>
        <tbody v-if="rows" class="divide-border divide-y">
          <tr
            v-for="row in rows"
            :key="rowKey(row)"
            class="group hover:bg-accent/60 transition-colors"
            :class="[
              selected.includes(rowKey(row)) && 'bg-primary/5',
              // The focus outline stays inside the row, which the table would clip.
              clickable && 'cursor-pointer focus-visible:-outline-offset-2',
            ]"
            :tabindex="clickable ? 0 : undefined"
            @click="clickable && $emit('open', row)"
            @keydown.enter.self="clickable && $emit('open', row)"
            @keydown.space.self.prevent="clickable && $emit('open', row)"
          >
            <td v-if="selectable" class="py-3 pl-4" @click.stop>
              <Checkbox
                :model-value="selected.includes(rowKey(row))"
                :aria-label="t('table.selectRow', { name: rowLabel(row) })"
                :disabled="!keys.includes(rowKey(row))"
                @update:model-value="(checked) => toggle(rowKey(row), checked === true)"
              />
            </td>
            <td v-for="column in columns" :key="column.key" class="px-4 py-3" :class="column.class">
              <slot :name="`cell-${column.key}`" :row />
            </td>
            <td v-if="$slots.actions" class="py-2 pr-3 pl-1" @click.stop>
              <div class="flex items-center justify-end gap-0.5"><slot name="actions" :row /></div>
            </td>
          </tr>
        </tbody>
        <tbody v-else aria-busy="true">
          <tr v-for="n in 4" :key="n" class="border-border border-b last:border-0">
            <td :colspan="columns.length + 2" class="px-4 py-4">
              <div
                class="bg-muted h-4 animate-pulse rounded"
                :style="{ width: `${70 - n * 10}%` }"
              />
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <footer
      v-if="rows?.length && total > pageSize"
      class="border-border text-muted-foreground flex items-center justify-between gap-3 border-t px-4 py-2 text-xs"
    >
      <span class="tabular-nums">
        {{ t('table.range', { from: first, to: first + rows.length - 1, total }) }}
      </span>
      <nav class="flex items-center gap-1" :aria-label="t('table.pagination')">
        <IconButton :label="t('table.previous')" :disabled="page <= 1" @click="page--">
          <ChevronLeft />
        </IconButton>
        <span class="tabular-nums">{{ page }} / {{ pages }}</span>
        <IconButton :label="t('table.next')" :disabled="page >= pages" @click="page++">
          <ChevronRight />
        </IconButton>
      </nav>
    </footer>
  </section>
</template>
