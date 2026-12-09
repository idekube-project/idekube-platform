<script setup lang="ts" generic="T">
import { ChevronLeft, ChevronRight, CircleAlert, Inbox, SearchX } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { errorText } from '@/i18n/errors'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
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

const keys = computed(() =>
  props.selectable
    ? (props.rows?.filter((row) => props.canSelect?.(row) ?? true).map(props.rowKey) ?? [])
    : [],
)
const pages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
const first = computed(() => (page.value - 1) * props.pageSize + 1)

watch(
  keys,
  (visible) => {
    const kept = selected.value.filter((key) => visible.includes(key))
    if (kept.length !== selected.value.length) selected.value = kept
  },
  { immediate: true },
)
// A page past the last, e.g. from a link, turns into the last once rows arrive.
watch([pages, () => props.rows], ([count, rows]) => {
  if (rows && page.value > count) page.value = count
})

const allSelected = computed({
  get: () =>
    keys.value.length === 0 || selected.value.length === 0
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
      v-if="selectable && selected.length"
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

    <div
      v-if="error && rows?.length"
      role="alert"
      class="bg-destructive/10 text-destructive border-border flex flex-wrap items-center justify-between gap-2 border-t px-4 py-2.5 text-sm"
    >
      <div class="flex min-w-0 items-center gap-2">
        <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
        <span class="shrink-0 font-medium">{{ t('table.refreshFailed') }}</span>
        <span class="min-w-0 truncate opacity-90">{{ errorText(error) }}</span>
      </div>
      <Button variant="outline" size="sm" @click="$emit('retry')">{{ t('common.retry') }}</Button>
    </div>

    <State
      v-if="error && !rows?.length"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    >
      <Button variant="outline" @click="$emit('retry')">{{ t('common.retry') }}</Button>
    </State>
    <State
      v-else-if="rows?.length === 0 && filtered"
      :icon="SearchX"
      :title="t('table.noMatches')"
      :body="t('table.noMatchesHint')"
    >
      <Button variant="outline" @click="$emit('reset')">{{ t('table.clearFilters') }}</Button>
    </State>
    <slot v-else-if="rows?.length === 0" name="empty">
      <State :icon="Inbox" :title="t('table.empty')" />
    </slot>
    <Table v-else class="border-t">
      <TableHeader>
        <TableRow class="hover:bg-transparent">
          <TableHead v-if="selectable" class="w-10 pl-4">
            <Checkbox
              v-model="allSelected"
              :disabled="keys.length === 0"
              :aria-label="t('table.selectAll')"
            />
          </TableHead>
          <TableHead
            v-for="column in columns"
            :key="column.key"
            scope="col"
            class="text-muted-foreground px-4 text-xs"
            :class="column.class"
          >
            {{ column.label }}
          </TableHead>
          <TableHead v-if="$slots.actions" class="w-px">
            <span class="sr-only">{{ t('table.actions') }}</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody v-if="rows">
        <TableRow
          v-for="row in rows"
          :key="rowKey(row)"
          class="group"
          :data-state="selected.includes(rowKey(row)) ? 'selected' : undefined"
          :class="
            // The focus outline stays inside the row, which the table would clip.
            clickable && 'cursor-pointer focus-visible:-outline-offset-2'
          "
          :tabindex="clickable ? 0 : undefined"
          @click="clickable && $emit('open', row)"
          @keydown.enter.self="clickable && $emit('open', row)"
          @keydown.space.self.prevent="clickable && $emit('open', row)"
        >
          <TableCell v-if="selectable" class="py-3 pl-4" @click.stop>
            <Checkbox
              :model-value="selected.includes(rowKey(row))"
              :aria-label="t('table.selectRow', { name: rowLabel(row) })"
              :disabled="!keys.includes(rowKey(row))"
              @update:model-value="(checked) => toggle(rowKey(row), checked === true)"
            />
          </TableCell>
          <TableCell
            v-for="column in columns"
            :key="column.key"
            class="px-4 py-3 whitespace-normal"
            :class="column.class"
          >
            <slot :name="`cell-${column.key}`" :row />
          </TableCell>
          <TableCell v-if="$slots.actions" class="py-2 pr-3 pl-1" @click.stop>
            <!-- Out of the way until the row is pointed at or focused, where
                 there is a pointer to point with. -->
            <div
              class="flex items-center justify-end gap-0.5 transition-opacity pointer-fine:opacity-0 pointer-fine:group-focus-within:opacity-100 pointer-fine:group-hover:opacity-100 pointer-fine:has-[[data-state=open]]:opacity-100"
            >
              <slot name="actions" :row />
            </div>
          </TableCell>
        </TableRow>
      </TableBody>
      <TableBody v-else aria-busy="true">
        <TableRow v-for="n in 4" :key="n" class="hover:bg-transparent">
          <TableCell :colspan="columns.length + 2" class="px-4 py-4">
            <Skeleton class="h-4" :style="{ width: `${70 - n * 10}%` }" />
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>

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
