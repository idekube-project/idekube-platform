<script setup lang="ts">
import { GaugeChart } from 'echarts/charts'
import * as echarts from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useChartTheme } from './theme'

echarts.use([GaugeChart, CanvasRenderer])

const props = defineProps<{
  label: string
  percent: number
  detail: string
  subdetail?: string
}>()

const theme = useChartTheme()
const el = ref<HTMLDivElement | null>(null)
const clamped = computed(() => Math.max(0, Math.min(100, Math.round(props.percent))))

let chart: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

function render() {
  if (!chart) return
  const t = theme.value
  const value = clamped.value
  const color = value >= 90 ? t.destructive : value >= 75 ? t.warning : t.primary

  chart.setOption(
    {
      animation: false,
      series: [
        {
          type: 'gauge',
          center: ['50%', '64%'],
          radius: '94%',
          startAngle: 205,
          endAngle: -25,
          min: 0,
          max: 100,
          progress: {
            show: true,
            width: 8,
            roundCap: true,
            itemStyle: { color },
          },
          axisLine: {
            roundCap: true,
            lineStyle: { width: 8, color: [[1, t.muted]] },
          },
          pointer: { show: false },
          axisTick: { show: false },
          splitLine: { show: false },
          axisLabel: { show: false },
          title: { show: false },
          detail: {
            valueAnimation: false,
            offsetCenter: [0, '-4%'],
            fontSize: 18,
            fontWeight: 600,
            color: t.foreground,
            formatter: '{value}%',
          },
          data: [{ value }],
        },
      ],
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

watch([clamped, theme], () => render())

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  chart?.dispose()
  chart = null
})
</script>

<template>
  <div
    class="bg-muted/30 border-border/60 flex min-w-0 flex-col items-center rounded-lg border px-2.5 pt-2 pb-2.5 text-center"
    role="meter"
    :aria-label="label"
    :aria-valuenow="clamped"
    aria-valuemin="0"
    aria-valuemax="100"
    :aria-valuetext="`${clamped}% — ${detail}`"
  >
    <span class="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">
      {{ label }}
    </span>
    <div ref="el" class="h-24 w-full max-w-36" aria-hidden="true" />
    <span class="text-foreground -mt-1 max-w-full truncate text-xs font-medium tabular-nums">
      {{ detail }}
    </span>
    <span
      v-if="subdetail"
      class="text-muted-foreground mt-0.5 max-w-full truncate text-[11px] tabular-nums"
    >
      {{ subdetail }}
    </span>
  </div>
</template>
