const numberFormatters = new Map<string, Intl.NumberFormat>()
const relativeFormatters = new Map<string, Intl.RelativeTimeFormat>()
const dateTimeFormatters = new Map<string, Intl.DateTimeFormat>()

function cached<T>(cache: Map<string, T>, key: string, create: () => T): T {
  let formatter = cache.get(key)
  if (!formatter) {
    formatter = create()
    cache.set(key, formatter)
  }
  return formatter
}

export const number = (value: number, locale: string, digits = 1) =>
  cached(
    numberFormatters,
    `${locale}\0digits:${digits}`,
    () => new Intl.NumberFormat(locale, { maximumFractionDigits: digits }),
  ).format(value)

const withUnit = (value: number, unit: string, locale: string) =>
  cached(
    numberFormatters,
    `${locale}\0unit:${unit}`,
    () => new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'short' }),
  ).format(value)

export const cores = (cpu_m: number, locale = 'en') => number(cpu_m / 1000, locale, 2)

export function size(mb: number, locale = 'en'): string {
  const units = ['MiB', 'GiB', 'TiB'] as const
  let value = mb
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${number(value, locale)} ${units[unit]}`
}

// Bytes of a file, in the units people read them in.
export function bytes(n: number, locale = 'en'): string {
  if (n < 1024) return `${number(n, locale, 0)} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB'] as const
  let value = n / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${number(value, locale)} ${units[unit]}`
}

const TIME_UNITS = [
  ['day', 86400],
  ['hour', 3600],
  ['minute', 60],
  ['second', 1],
] as const

export function duration(seconds: number, locale = 'en'): string {
  const parts: string[] = []
  let rest = seconds
  for (const [unit, length] of TIME_UNITS) {
    const count = Math.floor(rest / length)
    if (count) parts.push(withUnit(count, unit, locale))
    rest %= length
  }
  return parts.slice(0, 2).join(' ') || withUnit(0, 'second', locale)
}

export function relativeTime(iso: string, locale = 'en', now = Date.now()): string {
  const seconds = Math.round((new Date(iso).getTime() - now) / 1000)
  const [unit, length] = TIME_UNITS.find(([, length]) => Math.abs(seconds) >= length) ?? [
    'second',
    1,
  ]
  return cached(
    relativeFormatters,
    `${locale}\0short`,
    () => new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' }),
  ).format(Math.trunc(seconds / length), unit)
}

export const dateTime = (iso: string, locale = 'en') =>
  cached(
    dateTimeFormatters,
    `${locale}\0medium`,
    () => new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' }),
  ).format(new Date(iso))

export const credits = (value: number, locale = 'en') => number(value, locale, 2)

export const mbToGb = (mb: number) => Math.round((mb / 1024) * 100) / 100
export const gbToMb = (gb: number) => Math.round(gb * 1024)
