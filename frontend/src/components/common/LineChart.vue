<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'

/** A series of values over time, in seconds since the epoch. */
export interface Line {
  name: string
  points: { at: number; value: number }[]
}

// Lines over time, a colour each; the value axis starts at zero.
const props = defineProps<{ lines: Line[]; label: string; format: (value: number) => string }>()
const { locale, t } = useI18n()

const W = 600
const H = 180
const plot = useTemplateRef<HTMLElement>('plot')
const activeIndex = ref<number | null>(null)

const points = computed(() => props.lines.flatMap((l) => l.points))
const timestamps = computed(() => {
  const seen = new Set<number>()
  for (const p of points.value) seen.add(p.at)
  return [...seen].sort((a, b) => a - b)
})
const from = computed(() => (timestamps.value.length ? timestamps.value[0]! : 0))
const to = computed(() =>
  timestamps.value.length ? timestamps.value[timestamps.value.length - 1]! : 0,
)
const top = computed(() => Math.max(...points.value.map((p) => p.value), 0) * 1.1 || 1)
const x = (at: number) =>
  to.value === from.value ? W / 2 : ((at - from.value) / (to.value - from.value)) * W
const y = (value: number) => H - (value / top.value) * H
const xPercent = (at: number) => (x(at) / W) * 100
const yPercent = (value: number) => (y(value) / H) * 100
const path = (line: Line) =>
  line.points
    .map((p, i) => `${i ? 'L' : 'M'}${x(p.at).toFixed(1)},${y(p.value).toFixed(1)}`)
    .join('')
const colour = (i: number) => `var(--chart-${(i % 5) + 1})`
const time = (at: number) =>
  new Intl.DateTimeFormat(locale.value, {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(at * 1000)

watch(timestamps, (list) => {
  if (activeIndex.value !== null && activeIndex.value >= list.length) activeIndex.value = null
})

const activeAt = computed(() =>
  activeIndex.value !== null ? timestamps.value[activeIndex.value] : undefined,
)

const activeValues = computed(() => {
  const at = activeAt.value
  if (at === undefined) return []
  return props.lines
    .map((line, index) => {
      const point = line.points.find((p) => p.at === at)
      return point ? { name: line.name, value: point.value, colour: colour(index), at } : null
    })
    .filter((item): item is NonNullable<typeof item> => item !== null)
})

const singlePoints = computed(() =>
  props.lines.flatMap((line, index) =>
    line.points.length === 1
      ? [{ name: line.name, point: line.points[0]!, colour: colour(index) }]
      : [],
  ),
)

const tooltipStyle = computed(() => {
  if (activeAt.value === undefined) return undefined
  const pct = xPercent(activeAt.value)
  const translate = pct < 25 ? '0%' : pct > 75 ? '-100%' : '-50%'
  return { left: `${pct}%`, transform: `translateX(${translate})` }
})

const activeAnnouncement = computed(() => {
  if (activeAt.value === undefined || !activeValues.value.length) return ''
  const summary = activeValues.value
    .map((item) =>
      props.lines.length > 1
        ? `${item.name}: ${props.format(item.value)}`
        : props.format(item.value),
    )
    .join(', ')
  return `${time(activeAt.value)} — ${summary}`
})

function onPointerMove(event: PointerEvent) {
  const el = plot.value
  const list = timestamps.value
  if (!el || !list.length) return
  const rect = el.getBoundingClientRect()
  if (!rect.width) return
  const ratio = Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width))
  const target = from.value + ratio * (to.value - from.value)
  let best = 0
  let bestDist = Infinity
  for (let i = 0; i < list.length; i++) {
    const dist = Math.abs(list[i]! - target)
    if (dist < bestDist) {
      bestDist = dist
      best = i
    }
  }
  activeIndex.value = best
}

function onFocus() {
  if (timestamps.value.length && activeIndex.value === null) activeIndex.value = 0
}

function onBlur() {
  activeIndex.value = null
}

function onKeydown(event: KeyboardEvent) {
  const list = timestamps.value
  if (!list.length) return
  if (event.key === 'ArrowRight') {
    event.preventDefault()
    activeIndex.value = Math.min(list.length - 1, (activeIndex.value ?? -1) + 1)
  } else if (event.key === 'ArrowLeft') {
    event.preventDefault()
    activeIndex.value = Math.max(0, (activeIndex.value ?? list.length) - 1)
  } else if (event.key === 'Home') {
    event.preventDefault()
    activeIndex.value = 0
  } else if (event.key === 'End') {
    event.preventDefault()
    activeIndex.value = list.length - 1
  } else if (event.key === 'Escape') {
    activeIndex.value = null
  }
}
</script>

<template>
  <figure class="space-y-2">
    <div
      v-if="!points.length"
      role="status"
      :aria-label="label"
      class="border-border text-muted-foreground flex h-44 items-center justify-center rounded-lg border border-dashed text-sm"
    >
      {{ t('common.noData') }}
    </div>
    <div v-else class="relative pl-20">
      <div
        class="text-muted-foreground absolute inset-y-0 left-0 flex w-18 flex-col justify-between text-right text-[11px] tabular-nums"
        aria-hidden="true"
      >
        <span>{{ format(top) }}</span>
        <span>{{ format(top / 2) }}</span>
        <span>{{ format(0) }}</span>
      </div>
      <div
        ref="plot"
        tabindex="0"
        role="img"
        :aria-label="label"
        class="focus-visible:ring-ring/50 relative rounded-xs outline-none focus-visible:ring-2"
        @pointermove="onPointerMove"
        @pointerleave="activeIndex = null"
        @focus="onFocus"
        @blur="onBlur"
        @keydown="onKeydown"
      >
        <svg
          :viewBox="`0 0 ${W} ${H}`"
          preserveAspectRatio="none"
          class="border-border block h-44 w-full border-b border-l"
          aria-hidden="true"
        >
          <line
            :x1="0"
            :x2="W"
            :y1="H / 2"
            :y2="H / 2"
            class="stroke-border"
            stroke-dasharray="4 4"
            vector-effect="non-scaling-stroke"
          />
          <line
            v-if="activeAt !== undefined"
            :x1="x(activeAt)"
            :x2="x(activeAt)"
            :y1="0"
            :y2="H"
            class="stroke-muted-foreground/50"
            stroke-dasharray="2 2"
            vector-effect="non-scaling-stroke"
          />
          <path
            v-for="(line, i) in lines"
            :key="line.name"
            :d="path(line)"
            fill="none"
            :stroke="colour(i)"
            stroke-width="2"
            stroke-linejoin="round"
            vector-effect="non-scaling-stroke"
          >
            <title>{{ line.name }}</title>
          </path>
        </svg>
        <span
          v-for="item in singlePoints"
          :key="`single-${item.name}`"
          class="pointer-events-none absolute size-2 -translate-x-1/2 -translate-y-1/2 rounded-full"
          :style="{
            left: `${xPercent(item.point.at)}%`,
            top: `${yPercent(item.point.value)}%`,
            background: item.colour,
          }"
          aria-hidden="true"
        />
        <span
          v-for="item in activeValues"
          :key="`dot-${item.name}`"
          class="ring-background pointer-events-none absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2"
          :style="{
            left: `${xPercent(item.at)}%`,
            top: `${yPercent(item.value)}%`,
            background: item.colour,
          }"
          aria-hidden="true"
        />
        <div
          v-if="activeAt !== undefined && activeValues.length"
          role="tooltip"
          class="bg-popover text-popover-foreground border-border pointer-events-none absolute top-1 z-10 min-w-32 rounded-md border px-2.5 py-1.5 text-xs shadow-md"
          :style="tooltipStyle"
        >
          <p class="text-muted-foreground mb-1 tabular-nums">{{ time(activeAt) }}</p>
          <ul class="space-y-0.5">
            <li
              v-for="item in activeValues"
              :key="item.name"
              class="flex items-center justify-between gap-3 tabular-nums"
            >
              <span class="flex items-center gap-1.5 truncate">
                <span
                  class="size-2 shrink-0 rounded-full"
                  :style="{ background: item.colour }"
                  aria-hidden="true"
                />
                <span v-if="lines.length > 1" class="truncate">{{ item.name }}</span>
              </span>
              <span class="font-medium">{{ format(item.value) }}</span>
            </li>
          </ul>
        </div>
        <span class="sr-only" aria-live="polite">{{ activeAnnouncement }}</span>
      </div>
      <div
        class="text-muted-foreground mt-1 flex justify-between text-[11px] tabular-nums"
        aria-hidden="true"
      >
        <span>{{ time(from) }}</span>
        <span v-if="to !== from">{{ time(to) }}</span>
      </div>
    </div>
    <figcaption v-if="lines.length > 1" class="flex flex-wrap gap-x-4 gap-y-1 pl-20 text-xs">
      <span v-for="(line, i) in lines" :key="line.name" class="flex items-center gap-1.5">
        <span class="size-2.5 rounded-full" :style="{ background: colour(i) }" />{{ line.name }}
      </span>
    </figcaption>
  </figure>
</template>
