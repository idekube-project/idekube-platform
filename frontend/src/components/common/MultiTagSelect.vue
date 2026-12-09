<script setup lang="ts">
import { Check, ChevronsUpDown, Search, X } from 'lucide-vue-next'
import { computed, nextTick, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { cn } from '@/lib/utils'

export interface MultiTagOption {
  value: string
  label: string
}

const model = defineModel<string[]>({ required: true })
const props = defineProps<{
  options: MultiTagOption[]
  label?: string
  placeholder?: string
  disabled?: boolean
}>()

const { t } = useI18n()
const listId = useId()
const optionId = (index: number) => `${listId}-opt-${index}`

const open = ref(false)
const query = ref('')
const highlighted = ref(-1)
const searchInput = useTemplateRef<HTMLInputElement>('searchInput')
const listRef = useTemplateRef<HTMLElement>('listRef')

const byValue = computed(() => new Map(props.options.map((option) => [option.value, option])))
const labelOf = (value: string) => byValue.value.get(value)?.label ?? value

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return props.options
  return props.options.filter(
    (option) => option.label.toLowerCase().includes(q) || option.value.toLowerCase().includes(q),
  )
})

const selectedSet = computed(() => new Set(model.value))

const activeOptionId = computed(() =>
  open.value && highlighted.value >= 0 && highlighted.value < filtered.value.length
    ? optionId(highlighted.value)
    : undefined,
)

watch(filtered, (list) => {
  if (list.length === 0) highlighted.value = -1
  else if (highlighted.value < 0 || highlighted.value >= list.length) highlighted.value = 0
})

watch(open, async (isOpen) => {
  if (isOpen) {
    query.value = ''
    highlighted.value = filtered.value.length ? 0 : -1
    await nextTick()
    searchInput.value?.focus()
  }
})

function toggle(value: string) {
  if (props.disabled) return
  if (selectedSet.value.has(value)) {
    model.value = model.value.filter((item) => item !== value)
  } else {
    model.value = [...model.value, value]
  }
}

function remove(value: string) {
  if (props.disabled) return
  model.value = model.value.filter((item) => item !== value)
}

function clearAll() {
  if (props.disabled) return
  model.value = []
}

function scrollToHighlighted() {
  nextTick(() => {
    const id = highlighted.value >= 0 ? optionId(highlighted.value) : undefined
    const el = id ? listRef.value?.querySelector<HTMLElement>(`[id="${id}"]`) : undefined
    el?.scrollIntoView?.({ block: 'nearest' })
  })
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
    if (item) toggle(item.value)
  }
}
</script>

<template>
  <div class="space-y-2">
    <div v-if="model.length" class="flex flex-wrap items-center gap-1.5">
      <Badge
        v-for="value in model"
        :key="value"
        variant="soft"
        class="gap-1"
        :class="!disabled && 'pr-1'"
        :title="labelOf(value) !== value ? value : undefined"
      >
        <span>{{ labelOf(value) }}</span>
        <button
          v-if="!disabled"
          type="button"
          class="hover:bg-primary/15 rounded-sm p-0.5"
          :aria-label="t('tags.remove', { tag: labelOf(value) })"
          @click="remove(value)"
        >
          <X class="size-3" aria-hidden="true" />
        </button>
      </Badge>
      <Button
        v-if="!disabled && model.length > 1"
        type="button"
        variant="ghost"
        size="xs"
        class="text-muted-foreground h-6 px-1.5 text-xs"
        @click="clearAll"
      >
        {{ t('form.clearAll') }}
      </Button>
    </div>
    <p v-else-if="disabled" class="text-muted-foreground text-sm">{{ t('form.none') }}</p>

    <Popover v-if="!disabled" v-model:open="open">
      <PopoverTrigger as-child>
        <button
          type="button"
          role="combobox"
          :aria-label="label"
          :aria-expanded="open"
          aria-haspopup="listbox"
          :aria-controls="listId"
          :aria-activedescendant="activeOptionId"
          class="border-input hover:bg-accent/40 focus-visible:border-ring focus-visible:ring-ring/50 flex h-9 w-full items-center justify-between gap-2 rounded-md border bg-transparent px-3 text-sm shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-[3px]"
        >
          <span class="text-muted-foreground truncate">
            {{ placeholder ?? t('form.selectOptions') }}
          </span>
          <ChevronsUpDown
            class="text-muted-foreground size-4 shrink-0 opacity-60"
            aria-hidden="true"
          />
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        class="w-(--reka-popover-trigger-width) min-w-64 p-0"
        @keydown="onKeydown"
      >
        <div class="border-border flex items-center gap-2 border-b px-3 py-2">
          <Search class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <input
            ref="searchInput"
            v-model="query"
            type="text"
            role="combobox"
            aria-autocomplete="list"
            :aria-expanded="open"
            aria-haspopup="listbox"
            :aria-controls="listId"
            :aria-activedescendant="activeOptionId"
            class="placeholder:text-muted-foreground w-full bg-transparent text-sm outline-none"
            :placeholder="t('form.searchOptions')"
            :aria-label="t('form.searchOptions')"
          />
          <button
            v-if="query"
            type="button"
            class="text-muted-foreground hover:text-foreground rounded-sm p-0.5"
            :aria-label="t('common.clearSearch')"
            @click="query = ''"
          >
            <X class="size-3.5" aria-hidden="true" />
          </button>
        </div>
        <div
          :id="listId"
          ref="listRef"
          role="listbox"
          aria-multiselectable="true"
          :aria-label="label"
          class="max-h-60 overflow-y-auto p-1"
        >
          <button
            v-for="(option, index) in filtered"
            :id="optionId(index)"
            :key="option.value"
            type="button"
            role="option"
            :aria-selected="selectedSet.has(option.value)"
            :class="
              cn(
                'flex w-full items-start gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none',
                index === highlighted
                  ? 'bg-accent text-accent-foreground'
                  : 'hover:bg-accent hover:text-accent-foreground',
              )
            "
            @mouseenter="highlighted = index"
            @click="toggle(option.value)"
          >
            <span class="mt-0.5 flex size-4 shrink-0 items-center justify-center">
              <Check
                v-if="selectedSet.has(option.value)"
                class="text-primary size-4"
                aria-hidden="true"
              />
            </span>
            <span class="min-w-0 flex-1">
              <span class="block truncate">{{ option.label }}</span>
              <span
                v-if="option.label !== option.value"
                class="text-muted-foreground block truncate font-mono text-xs"
              >
                {{ option.value }}
              </span>
            </span>
          </button>
          <p v-if="!filtered.length" class="text-muted-foreground px-3 py-4 text-center text-sm">
            {{ options.length ? t('form.noOptions') : t('form.noOptionsAvailable') }}
          </p>
        </div>
      </PopoverContent>
    </Popover>
  </div>
</template>
