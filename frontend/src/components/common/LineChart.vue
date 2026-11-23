<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

/** A series of values over time, in seconds since the epoch. */
export interface Line {
  name: string
  points: { at: number; value: number }[]
}

// Lines over time, a colour each; the value axis starts at zero.
const props = defineProps<{ lines: Line[]; label: string; format: (value: number) => string }>()
const { locale } = useI18n()

const W = 600
const H = 180
const points = computed(() => props.lines.flatMap((l) => l.points))
const from = computed(() => Math.min(...points.value.map((p) => p.at)))
const to = computed(() => Math.max(...points.value.map((p) => p.at)))
const top = computed(() => Math.max(...points.value.map((p) => p.value), 0) * 1.1 || 1)
const x = (at: number) => ((at - from.value) / (to.value - from.value || 1)) * W
const y = (value: number) => H - (value / top.value) * H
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
</script>

<template>
  <figure class="space-y-2">
    <div class="relative pl-20">
      <div
        class="text-muted-foreground absolute inset-y-0 left-0 flex w-18 flex-col justify-between text-right text-[11px] tabular-nums"
        aria-hidden="true"
      >
        <span>{{ format(top) }}</span>
        <span>{{ format(top / 2) }}</span>
        <span>{{ format(0) }}</span>
      </div>
      <svg
        :viewBox="`0 0 ${W} ${H}`"
        preserveAspectRatio="none"
        class="border-border h-44 w-full border-b border-l"
        role="img"
        :aria-label="label"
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
      <div
        v-if="points.length"
        class="text-muted-foreground mt-1 flex justify-between text-[11px] tabular-nums"
        aria-hidden="true"
      >
        <span>{{ time(from) }}</span>
        <span>{{ time(to) }}</span>
      </div>
    </div>
    <figcaption v-if="lines.length > 1" class="flex flex-wrap gap-x-4 gap-y-1 pl-20 text-xs">
      <span v-for="(line, i) in lines" :key="line.name" class="flex items-center gap-1.5">
        <span class="size-2.5 rounded-full" :style="{ background: colour(i) }" />{{ line.name }}
      </span>
    </figcaption>
  </figure>
</template>
