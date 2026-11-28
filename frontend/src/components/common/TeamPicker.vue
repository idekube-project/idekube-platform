<script setup lang="ts">
import {
  Check,
  ChevronsUpDown,
  Globe,
  LoaderCircle,
  Search,
  UserRound,
  UsersRound,
} from 'lucide-vue-next'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { cn } from '@/lib/utils'

export interface TeamPickerItem {
  id: string
  name: string
  personal?: boolean
  global?: boolean
  label?: string
}

const props = withDefaults(
  defineProps<{
    teams: TeamPickerItem[]
    pinned?: TeamPickerItem[]
    selectedId?: string
    selectedItem?: TeamPickerItem
    align?: 'start' | 'center' | 'end'
    placeholder?: string
    disabled?: boolean
    ariaLabel?: string
    contentClass?: string
    serverSearch?: boolean
    loading?: boolean
    hasMore?: boolean
  }>(),
  {
    align: 'start',
  },
)

const emit = defineEmits<{
  select: [id: string]
  search: [query: string]
  loadMore: []
}>()

const { t } = useI18n()
const open = ref(false)
const query = ref('')
const highlighted = ref(0)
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
  const idx = filtered.value.findIndex((team) => team.id === props.selectedId)
  highlighted.value = idx >= 0 ? idx : 0
  await nextTick()
  searchBox.value?.querySelector('input')?.focus()
})

function close() {
  open.value = false
}

function choose(id: string) {
  emit('select', id)
  close()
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
    if (item) choose(item.id)
  }
}

function scrollToHighlighted() {
  nextTick(() => {
    const el = listRef.value?.children[highlighted.value] as HTMLElement | undefined
    el?.scrollIntoView({ block: 'nearest' })
  })
}

const iconOf = (team: TeamPickerItem) =>
  team.global ? Globe : team.personal ? UserRound : UsersRound
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <slot name="trigger" :open="open">
        <button
          type="button"
          :disabled="disabled"
          :aria-label="ariaLabel"
          :aria-expanded="open"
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
            :placeholder="t('team.search')"
            :aria-label="t('team.search')"
          />
        </InputGroup>
      </div>
      <Separator />
      <div
        ref="listRef"
        role="listbox"
        :aria-label="ariaLabel ?? t('team.label')"
        class="max-h-64 overflow-y-auto p-1"
      >
        <button
          v-for="(team, index) in filtered"
          :key="team.id"
          type="button"
          role="option"
          :aria-selected="team.id === selectedId"
          :class="
            cn(
              'flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none',
              index === highlighted
                ? 'bg-accent text-accent-foreground'
                : 'hover:bg-accent hover:text-accent-foreground',
            )
          "
          @mouseenter="highlighted = index"
          @click="choose(team.id)"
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
        <p
          v-if="filtered.length === 0 && !loading"
          class="text-muted-foreground px-2 py-4 text-center text-sm"
        >
          {{ t('team.noMatch') }}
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
      <template v-if="$slots.footer">
        <Separator />
        <div class="p-1">
          <slot name="footer" :close="close" />
        </div>
      </template>
    </PopoverContent>
  </Popover>
</template>
