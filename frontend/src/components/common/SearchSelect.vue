<script setup lang="ts">
import { Check, ChevronsUpDown, LoaderCircle, Search } from 'lucide-vue-next'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { cn } from '@/lib/utils'

export interface SearchSelectOption {
  value: string
  label: string
  disabled?: boolean
}

const model = defineModel<string>({ required: true })

const props = withDefaults(
  defineProps<{
    options: SearchSelectOption[]
    pinned?: SearchSelectOption[]
    selectedLabel?: string
    placeholder?: string
    searchPlaceholder?: string
    emptyText?: string
    ariaLabel?: string
    disabled?: boolean
    serverSearch?: boolean
    loading?: boolean
    hasMore?: boolean
    align?: 'start' | 'center' | 'end'
    contentClass?: string
  }>(),
  {
    align: 'start',
  },
)

const emit = defineEmits<{
  search: [query: string]
  loadMore: []
}>()

const { t } = useI18n()
const open = ref(false)
const query = ref('')
const highlighted = ref(0)
const searchBox = ref<HTMLElement>()
const listRef = ref<HTMLElement>()

const pinnedList = computed(() => props.pinned ?? [])
const allOptions = computed(() => [...pinnedList.value, ...props.options])

const selected = computed(() => allOptions.value.find((opt) => opt.value === model.value))
const displayLabel = computed(() => selected.value?.label ?? props.selectedLabel ?? '')

const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (props.serverSearch) {
    const matchedPinned = needle
      ? pinnedList.value.filter((opt) => opt.label.toLowerCase().includes(needle))
      : pinnedList.value
    const seen = new Set(matchedPinned.map((opt) => opt.value))
    return [...matchedPinned, ...props.options.filter((opt) => !seen.has(opt.value))]
  }
  if (!needle) return allOptions.value
  return allOptions.value.filter((opt) => opt.label.toLowerCase().includes(needle))
})

watch(query, (next) => {
  if (props.serverSearch) emit('search', next)
})

watch(filtered, (list) => {
  if (highlighted.value >= list.length) highlighted.value = Math.max(0, list.length - 1)
})

watch(open, async (isOpen) => {
  if (!isOpen) {
    if (query.value) query.value = ''
    return
  }
  const idx = filtered.value.findIndex((opt) => opt.value === model.value)
  highlighted.value = idx >= 0 ? idx : 0
  await nextTick()
  searchBox.value?.querySelector('input')?.focus()
})

function choose(opt: SearchSelectOption) {
  if (opt.disabled) return
  model.value = opt.value
  open.value = false
}

function onKeydown(event: KeyboardEvent) {
  const list = filtered.value
  if (list.length === 0) return
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    highlighted.value = (highlighted.value + 1) % list.length
    scrollToHighlighted()
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    highlighted.value = (highlighted.value - 1 + list.length) % list.length
    scrollToHighlighted()
  } else if (event.key === 'Enter') {
    event.preventDefault()
    const item = list[highlighted.value]
    if (item) choose(item)
  }
}

function scrollToHighlighted() {
  nextTick(() => {
    const el = listRef.value?.children[highlighted.value] as HTMLElement | undefined
    el?.scrollIntoView({ block: 'nearest' })
  })
}
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <button
        type="button"
        :disabled="disabled"
        :aria-label="ariaLabel"
        :aria-expanded="open"
        class="border-input bg-background ring-offset-background placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 dark:bg-input/30 dark:hover:bg-input/50 flex h-9 w-full items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-3 disabled:cursor-not-allowed disabled:opacity-50"
      >
        <span
          class="min-w-0 flex-1 truncate text-left"
          :class="!displayLabel && 'text-muted-foreground'"
        >
          {{ displayLabel || placeholder || '' }}
        </span>
        <ChevronsUpDown
          class="text-muted-foreground size-4 shrink-0 opacity-60"
          aria-hidden="true"
        />
      </button>
    </PopoverTrigger>
    <PopoverContent
      :align="align"
      :class="cn('w-(--reka-popover-trigger-width) min-w-60 p-0', contentClass)"
      @keydown="onKeydown"
    >
      <div ref="searchBox" class="p-2">
        <InputGroup class="h-8">
          <InputGroupAddon>
            <LoaderCircle v-if="loading" class="size-3.5 animate-spin" aria-hidden="true" />
            <Search v-else aria-hidden="true" />
          </InputGroupAddon>
          <InputGroupInput
            v-model="query"
            type="search"
            :placeholder="searchPlaceholder ?? t('common.search')"
            :aria-label="searchPlaceholder ?? t('common.search')"
          />
        </InputGroup>
      </div>
      <Separator />
      <div
        ref="listRef"
        role="listbox"
        :aria-label="ariaLabel"
        class="max-h-64 overflow-y-auto p-1"
      >
        <button
          v-for="(opt, index) in filtered"
          :key="opt.value"
          type="button"
          role="option"
          :disabled="opt.disabled"
          :aria-selected="opt.value === model"
          :class="
            cn(
              'flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none disabled:cursor-not-allowed disabled:opacity-50',
              index === highlighted
                ? 'bg-accent text-accent-foreground'
                : 'hover:bg-accent hover:text-accent-foreground',
            )
          "
          @mouseenter="highlighted = index"
          @click="choose(opt)"
        >
          <span class="min-w-0 flex-1 truncate">{{ opt.label }}</span>
          <Check
            v-if="opt.value === model"
            class="text-primary size-4 shrink-0"
            aria-hidden="true"
          />
        </button>
        <p
          v-if="filtered.length === 0 && !loading"
          class="text-muted-foreground px-2 py-4 text-center text-sm"
        >
          {{ emptyText ?? t('table.noMatches') }}
        </p>
        <button
          v-if="hasMore"
          type="button"
          :disabled="loading"
          class="text-primary hover:bg-accent mt-1 flex w-full items-center justify-center gap-1.5 rounded-sm px-2 py-1.5 text-xs font-medium transition-colors disabled:opacity-50"
          @click="emit('loadMore')"
        >
          <LoaderCircle v-if="loading" class="size-3.5 animate-spin" aria-hidden="true" />
          {{ t('common.loadMore') }}
        </button>
      </div>
    </PopoverContent>
  </Popover>
</template>
