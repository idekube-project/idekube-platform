import { useI18n } from 'vue-i18n'
import { cores, number, size } from '@/lib/format'

// How usage reads: cores, sizes and rates in the reader's language.
export function useUsageText() {
  const { locale } = useI18n()
  // A sliver of a core reads in thousandths, not as none.
  const cpu = (m: number) =>
    m > 0 && m < 10 ? `${number(m / 1000, locale.value, 3)} vCPU` : `${cores(m, locale.value)} vCPU`
  const memory = (mb: number) => size(mb, locale.value)
  const rate = (bps: number) => {
    const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s']
    let value = bps
    let unit = 0
    while (value >= 1024 && unit < units.length - 1) {
      value /= 1024
      unit++
    }
    return `${number(value, locale.value, value < 10 ? 1 : 0)} ${units[unit]}`
  }
  return { cpu, memory, rate }
}
