<script setup lang="ts">
import {
  Check,
  ChevronsUpDown,
  CircleAlert,
  Globe,
  LoaderCircle,
  Search,
  UserRound,
  UsersRound,
} from 'lucide-vue-next'
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { errorText } from '@/i18n/errors'
import { cn } from '@/lib/utils'

export interface TeamPickerItem {
  id: string
  name: string
  personal?: boolean
  global?: boolean
  label?: string
  disabled?: boolean
}

const props = withDefaults(
  defineProps<{
    teams: TeamPickerItem[]
    pinned?: TeamPickerItem[]
    selectedId?: string
    selectedItem?: TeamPickerItem
    align?: 'start' | 'center' | 'end'
    placeholder?: string
    emptyText?: string
    disabled?: boolean
    ariaLabel?: string
    contentClass?: string
    serverSearch?: boolean
    loading?: boolean
    hasMore?: boolean
    error?: unknown
  }>(),
  {
    align: 'start',
  },
)

const emit = defineEmits<{
  select: [id: string]
  search: [query: string]
  loadMore: []
  retry: []
}>()

const { t } = useI18n()
const listId = useId()
const optionId = (index: number) => `${listId}-opt-${index}`

const open = ref(false)
const query = ref('')
const highlighted = ref(-1)
const searchBox = ref<HTMLElement>()
const listRef = ref<HTMLElement>()

const displayOf = (team: TeamPickerItem) => team.label ?? team.name
const pinnedList = computed(() => props.pinned ?? [])
const allTeams = computed(() => [...pinnedList.value, ...props.teams])

const selected = computed(
  () =>
    allTeams.value.find((team) => team.id === props.selectedId) ??
    (props.selectedItem && props.selectedItem.id === props.selectedId
      ? props.selectedItem
      : undefined),
)

const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (props.serverSearch) {
    const matchedPinned = needle
      ? pinnedList.value.filter(
          (team) =>
            displayOf(team).toLowerCase().includes(needle) ||
            team.name.toLowerCase().includes(needle),
        )
      : pinnedList.value
    const seen = new Set(matchedPinned.map((team) => team.id))
    return [...matchedPinned, ...props.teams.filter((team) => !seen.has(team.id))]
  }
  if (!needle) return allTeams.value
  return allTeams.value.filter(
    (team) =>
      displayOf(team).toLowerCase().includes(needle) || team.name.toLowerCase().includes(needle),
  )
})

const emptyMessage = computed(
  () => props.emptyText ?? (query.value.trim() ? t('team.noMatch') : t('common.noItems')),
)

const activeOptionId = computed(() =>
  open.value && highlighted.value >= 0 && highlighted.value < filtered.value.length
    ? optionId(highlighted.value)
    : undefined,
)

function firstEnabledIndex(list: TeamPickerItem[]) {
  return list.findIndex((team) => !team.disabled)
}

watch(query, (next) => {
  if (props.serverSearch) emit('search', next)
})

watch(filtered, (list) => {
  if (
    highlighted.value < 0 ||
    highlighted.value >= list.length ||
    list[highlighted.value]?.disabled
  ) {
    highlighted.value = firstEnabledIndex(list)
  }
})

watch(open, async (isOpen) => {
  if (!isOpen) {
    if (query.value) query.value = ''
    return
  }
  const idx = filtered.value.findIndex((team) => team.id === props.selectedId && !team.disabled)
  highlighted.value = idx >= 0 ? idx : firstEnabledIndex(filtered.value)
  await nextTick()
  searchBox.value?.querySelector('input')?.focus()
})

function close() {
  open.value = false
}

function choose(team: TeamPickerItem) {
  if (team.disabled) return
  emit('select', team.id)
  close()
}

function stepHighlight(delta: 1 | -1) {
  const list = filtered.value
  if (list.length === 0) {
    highlighted.value = -1
    return
  }
  const start =
    highlighted.value < 0 || highlighted.value >= list.length
      ? delta > 0
        ? -1
        : 0
      : highlighted.value
  for (let step = 1; step <= list.length; step++) {
    const idx = (start + delta * step + list.length) % list.length
    if (!list[idx]?.disabled) {
      highlighted.value = idx
      scrollToHighlighted()
      return
    }
  }
  highlighted.value = -1
}

function onKeydown(event: KeyboardEvent) {
  const list = filtered.value
  if (list.length === 0) return
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    stepHighlight(1)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    stepHighlight(-1)
  } else if (event.key === 'Enter') {
    event.preventDefault()
    if (highlighted.value >= 0) {
      const item = list[highlighted.value]
      if (item && !item.disabled) choose(item)
    }
  }
}

function scrollToHighlighted() {
  nextTick(() => {
    const id = highlighted.value >= 0 ? optionId(highlighted.value) : undefined
    const el = id ? listRef.value?.querySelector<HTMLElement>(`[id="${id}"]`) : undefined
    el?.scrollIntoView?.({ block: 'nearest' })
  })
}

const iconOf = (team: TeamPickerItem) =>
  team.global ? Globe : team.personal ? UserRound : UsersRound
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <slot name="trigger" :open="open" :list-id="listId" :active-option-id="activeOptionId">
        <button
          type="button"
          role="combobox"
          :disabled="disabled"
          :aria-label="ariaLabel"
          :aria-expanded="open"
          aria-haspopup="listbox"
          :aria-controls="listId"
          :aria-activedescendant="activeOptionId"
          class="border-input bg-background ring-offset-background placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 dark:bg-input/30 dark:hover:bg-input/50 flex h-9 w-full items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm shadow-xs transition-[color,box-shadow] outline-none focus-visible:ring-3 disabled:cursor-not-allowed disabled:opacity-50"
        >
          <span class="flex min-w-0 items-center gap-2">
            <component
              :is="iconOf(selected)"
              v-if="selected"
              class="text-muted-foreground size-4 shrink-0"
              aria-hidden="true"
            />
            <span class="truncate" :class="!selected && 'text-muted-foreground'">
              {{ selected ? displayOf(selected) : (placeholder ?? t('team.label')) }}
            </span>
          </span>
          <ChevronsUpDown
            class="text-muted-foreground size-4 shrink-0 opacity-60"
            aria-hidden="true"
          />
        </button>
      </slot>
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
            role="combobox"
            aria-autocomplete="list"
            :aria-expanded="open"
            aria-haspopup="listbox"
            :aria-controls="listId"
            :aria-activedescendant="activeOptionId"
            :placeholder="t('team.search')"
            :aria-label="t('team.search')"
          />
        </InputGroup>
      </div>
      <Separator />
      <div
        :id="listId"
        ref="listRef"
        role="listbox"
        :aria-label="ariaLabel ?? t('team.label')"
        class="max-h-64 overflow-y-auto p-1"
      >
        <button
          v-for="(team, index) in filtered"
          :id="optionId(index)"
          :key="team.id"
          type="button"
          role="option"
          :disabled="team.disabled"
          :aria-disabled="team.disabled || undefined"
          :aria-selected="team.id === selectedId"
          :class="
            cn(
              'flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none disabled:cursor-not-allowed disabled:opacity-50',
              index === highlighted && !team.disabled
                ? 'bg-accent text-accent-foreground'
                : 'hover:bg-accent hover:text-accent-foreground',
            )
          "
          @mouseenter="!team.disabled && (highlighted = index)"
          @click="choose(team)"
        >
          <component
            :is="iconOf(team)"
            class="text-muted-foreground size-4 shrink-0"
            aria-hidden="true"
          />
          <span class="min-w-0 flex-1 truncate">{{ displayOf(team) }}</span>
          <Check
            v-if="team.id === selectedId"
            class="text-primary size-4 shrink-0"
            aria-hidden="true"
          />
        </button>
        <div
          v-if="loading && filtered.length === 0"
          role="status"
          aria-live="polite"
          class="text-muted-foreground flex items-center justify-center gap-2 px-2 py-4 text-sm"
        >
          <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
          <span>{{ t('common.loading') }}</span>
        </div>
        <div
          v-else-if="error && !loading && filtered.length === 0"
          role="alert"
          class="text-destructive space-y-2 px-2 py-3 text-center text-sm"
        >
          <div class="flex items-center justify-center gap-1.5 font-medium">
            <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
            <span>{{ t('table.loadFailed') }}</span>
          </div>
          <p class="text-muted-foreground text-xs">{{ errorText(error) }}</p>
          <Button type="button" variant="outline" size="xs" @click="emit('retry')">
            {{ t('common.retry') }}
          </Button>
        </div>
        <p
          v-else-if="filtered.length === 0 && !loading"
          class="text-muted-foreground px-2 py-4 text-center text-sm"
        >
          {{ emptyMessage }}
        </p>
        <div
          v-if="error && !loading && filtered.length > 0"
          role="alert"
          class="bg-destructive/10 text-destructive mt-1 flex items-center justify-between gap-2 rounded-sm px-2 py-1.5 text-xs"
        >
          <span class="min-w-0 truncate">{{ errorText(error) }}</span>
          <Button type="button" variant="outline" size="xs" class="shrink-0" @click="emit('retry')">
            {{ t('common.retry') }}
          </Button>
        </div>
        <button
          v-if="hasMore && !error"
          type="button"
          :disabled="loading"
          class="text-primary hover:bg-accent mt-1 flex w-full items-center justify-center gap-1.5 rounded-sm px-2 py-1.5 text-xs font-medium transition-colors disabled:opacity-50"
          @click="emit('loadMore')"
        >
          <LoaderCircle v-if="loading" class="size-3.5 animate-spin" aria-hidden="true" />
          {{ t('common.loadMore') }}
        </button>
      </div>
      <template v-if="$slots.footer">
        <Separator />
        <div class="p-1">
          <slot name="footer" :close="close" />
        </div>
      </template>
    </PopoverContent>
  </Popover>
</template>
