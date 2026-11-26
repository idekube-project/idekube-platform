<script setup lang="ts">
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import * as echarts from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChartTheme } from './theme'

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])

export interface MetricLine {
  name: string
  points: { at: number; value: number }[]
}

const props = withDefaults(
  defineProps<{
    lines: MetricLine[]
    label: string
    format: (value: number) => string
    height?: number
    max?: number
  }>(),
  { height: 220 },
)

const { locale } = useI18n()
const theme = useChartTheme()
const el = ref<HTMLDivElement | null>(null)

let chart: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

const formatTime = (ms: number, withDate: boolean) =>
  new Intl.DateTimeFormat(
    locale.value,
    withDate
      ? { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }
      : { hour: '2-digit', minute: '2-digit' },
  ).format(ms)

function render() {
  if (!chart) return
  const t = theme.value
  const all = props.lines.flatMap((line) => line.points)
  const minAt = all.length ? Math.min(...all.map((p) => p.at)) : 0
  const maxAt = all.length ? Math.max(...all.map((p) => p.at)) : 0
  const multiDay = maxAt - minAt > 20 * 3600
  const showLegend = props.lines.length > 1

  chart.setOption(
    {
      animation: false,
      color: t.series,
      grid: {
        top: 14,
        right: 16,
        bottom: showLegend ? 44 : 26,
        left: 12,
        containLabel: true,
      },
      tooltip: {
        trigger: 'axis',
        backgroundColor: t.popover,
        borderColor: t.border,
        borderWidth: 1,
        textStyle: { color: t.popoverForeground, fontSize: 12 },
        axisPointer: {
          type: 'line',
          lineStyle: { color: t.mutedForeground, type: 'dashed', width: 1 },
        },
        formatter: (params: unknown) => {
          const items = (Array.isArray(params) ? params : [params]) as {
            seriesName?: string
            color?: string
            value?: [number, number]
          }[]
          if (!items.length) return ''
          const ts = items[0]?.value?.[0]
          const header =
            typeof ts === 'number'
              ? `<div style="margin-bottom:4px;font-weight:600;font-variant-numeric:tabular-nums">${formatTime(ts, true)}</div>`
              : ''
          const rows = items
            .map((item) => {
              const val = typeof item.value?.[1] === 'number' ? props.format(item.value[1]) : '—'
              const dot = `<span style="display:inline-block;width:8px;height:8px;border-radius:9999px;background:${item.color ?? t.primary};margin-right:6px"></span>`
              return `<div style="display:flex;align-items:center;justify-content:space-between;gap:14px;font-variant-numeric:tabular-nums"><span>${dot}${esc(item.seriesName ?? '')}</span><strong>${esc(val)}</strong></div>`
            })
            .join('')
          return header + rows
        },
      },
      legend: {
        show: showLegend,
        bottom: 0,
        left: 0,
        icon: 'roundRect',
        itemWidth: 10,
        itemHeight: 3,
        textStyle: { color: t.mutedForeground, fontSize: 11 },
      },
      xAxis: {
        type: 'time',
        axisLine: { lineStyle: { color: t.border } },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: {
          color: t.mutedForeground,
          fontSize: 11,
          hideOverlap: true,
          formatter: (val: number) => formatTime(val, multiDay),
        },
      },
      yAxis: {
        type: 'value',
        min: 0,
        max: props.max,
        splitNumber: 4,
        axisLine: { show: false },
        axisTick: { show: false },
        splitLine: { lineStyle: { color: t.border, type: 'dashed' } },
        axisLabel: {
          color: t.mutedForeground,
          fontSize: 11,
          formatter: (val: number) => props.format(val),
        },
      },
      series: props.lines.map((line) => ({
        name: line.name,
        type: 'line',
        showSymbol: false,
        symbolSize: 5,
        smooth: 0.15,
        lineStyle: { width: 2 },
        areaStyle: { opacity: 0.12 },
        data: line.points.map((p) => [p.at * 1000, p.value]),
      })),
    },
    true,
  )
}

onMounted(() => {
  if (!el.value) return
  chart = echarts.init(el.value)
  render()
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => chart?.resize())
    resizeObserver.observe(el.value)
  }
})

watch([() => props.lines, () => props.format, () => props.max, locale, theme], () => render(), {
  deep: true,
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  chart?.dispose()
  chart = null
})
</script>

<template>
  <div
    ref="el"
    class="w-full min-w-0"
    :style="{ height: `${height}px` }"
    role="img"
    :aria-label="label"
  />
</template>
