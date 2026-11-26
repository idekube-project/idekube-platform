import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { dark, palette } from '@/composables/theme'

export interface ChartTheme {
  primary: string
  warning: string
  destructive: string
  foreground: string
  mutedForeground: string
  muted: string
  border: string
  popover: string
  popoverForeground: string
  series: string[]
}

function readVar(styles: CSSStyleDeclaration, name: string, fallback: string): string {
  return styles.getPropertyValue(name).trim() || fallback
}

export function readChartTheme(): ChartTheme {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return {
      primary: '#2563eb',
      warning: '#9a5b00',
      destructive: '#c62828',
      foreground: '#0f172a',
      mutedForeground: '#556275',
      muted: '#f1f5f9',
      border: '#e2e8f0',
      popover: '#ffffff',
      popoverForeground: '#0f172a',
      series: ['#2563eb', '#c2410c', '#6d28d9', '#15803d', '#a16207'],
    }
  }
  const styles = getComputedStyle(document.documentElement)
  const primary = readVar(styles, '--primary', '#2563eb')
  return {
    primary,
    warning: readVar(styles, '--warning', '#9a5b00'),
    destructive: readVar(styles, '--destructive', '#c62828'),
    foreground: readVar(styles, '--foreground', '#0f172a'),
    mutedForeground: readVar(styles, '--muted-foreground', '#556275'),
    muted: readVar(styles, '--muted', '#f1f5f9'),
    border: readVar(styles, '--border', '#e2e8f0'),
    popover: readVar(styles, '--popover', '#ffffff'),
    popoverForeground: readVar(styles, '--popover-foreground', '#0f172a'),
    series: [
      readVar(styles, '--chart-1', primary),
      readVar(styles, '--chart-2', '#c2410c'),
      readVar(styles, '--chart-3', '#6d28d9'),
      readVar(styles, '--chart-4', '#15803d'),
      readVar(styles, '--chart-5', '#a16207'),
    ],
  }
}

export function useChartTheme() {
  const tokens = ref<ChartTheme>(readChartTheme())
  const refresh = () => {
    tokens.value = readChartTheme()
  }

  watch([dark, palette], () => {
    requestAnimationFrame(refresh)
  })

  let observer: MutationObserver | null = null
  onMounted(() => {
    refresh()
    if (typeof MutationObserver !== 'undefined') {
      observer = new MutationObserver(refresh)
      observer.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['class', 'style', 'data-palette'],
      })
    }
  })
  onBeforeUnmount(() => observer?.disconnect())

  return tokens
}
