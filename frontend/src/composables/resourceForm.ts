import { computed } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import { useAccelerators } from './accelerators'

type Usage = Schemas['Usage']
export type DeviceRequest = Schemas['AcceleratorRequest']

/** The least a workspace runs with, as the API takes it. */
export const workspaceFloor = { cpu_m: 100, memory_mb: 128 } as const

/** What workspaces being changed hold now, counted as free while they are. */
export interface Held {
  cpu_m: number
  memory_mb: number
  gpu: number
  accelerator: string
  devices?: DeviceRequest[]
}

export function deviceMap(
  held: Pick<Held, 'gpu' | 'accelerator' | 'devices'>,
): Record<string, number> {
  if (held.devices) {
    const out: Record<string, number> = {}
    for (const d of held.devices) {
      if (d.class && d.count > 0) out[d.class] = (out[d.class] ?? 0) + d.count
    }
    return out
  }
  return held.gpu > 0 && held.accelerator ? { [held.accelerator]: held.gpu } : {}
}

export function totalDevices(held: Pick<Held, 'gpu' | 'devices'>): number {
  if (held.devices) return held.devices.reduce((sum, d) => sum + (d.count > 0 ? d.count : 0), 0)
  return held.gpu
}

/**
 * What each of count workspaces may run with at most, of what a team has
 * left: what those being changed hold counts as free.
 */
export function freeEach(usage: Usage | undefined, held: Held, tier: string, count = 1) {
  if (!usage) return undefined
  const { quota, used } = usage
  const each = (left: number) => Math.floor(left / Math.max(count, 1))
  const heldByClass = deviceMap(held)
  const heldTotal = totalDevices(held)
  const tierLimit = quota.accelerators?.[tier]
  const tierFree =
    tierLimit === undefined
      ? Infinity
      : tierLimit - (used.accelerators?.[tier] ?? 0) + (heldByClass[tier] ?? 0)
  return {
    cpu_m: each(quota.cpu_m - used.cpu_m + held.cpu_m),
    memory_mb: each(quota.memory_mb - used.memory_mb + held.memory_mb),
    gpu: each(Math.min(quota.gpu - used.gpu + heldTotal, tierFree)),
    storage_mb: each(quota.storage_mb - used.storage_mb),
  }
}

/**
 * Maximum devices of `tier` a single row may request given the other rows
 * already chosen in `current`, the team's quota, and what `held` releases.
 */
export function freeForClass(
  usage: Usage | undefined,
  held: Held | undefined,
  current: DeviceRequest[],
  tier: string,
  count = 1,
): number {
  const otherTotal = current.reduce(
    (sum, d) => sum + (d.class !== tier && d.count > 0 ? d.count : 0),
    0,
  )
  const specCap = Math.max(0, 64 - otherTotal)
  if (!usage) return specCap
  const { quota, used } = usage
  const heldByClass = held ? deviceMap(held) : {}
  const heldTotal = held ? totalDevices(held) : 0
  const n = Math.max(count, 1)
  const remainingTotal = Math.floor((quota.gpu - used.gpu + heldTotal - n * otherTotal) / n)
  const tierLimit = quota.accelerators?.[tier]
  const remainingTier =
    tierLimit === undefined
      ? Infinity
      : Math.floor((tierLimit - (used.accelerators?.[tier] ?? 0) + (heldByClass[tier] ?? 0)) / n)
  return Math.max(0, Math.min(specCap, remainingTotal, remainingTier))
}

/**
 * What a team holds once count workspaces run with resources instead of
 * what they held, and added more exist with homes of storage_mb.
 */
export function projectUsage(
  usage: Usage,
  held: Held,
  form: Held & { storage_mb: number },
  count: number,
  added: number,
  running: boolean,
): Usage {
  const { quota, used } = usage
  const heldGpu = totalDevices(held)
  const formGpu = totalDevices(form)
  const devices = { ...used.accelerators }
  for (const [cls, n] of Object.entries(deviceMap(held))) {
    devices[cls] = (devices[cls] ?? 0) - n
  }
  if (running) {
    for (const [cls, n] of Object.entries(deviceMap(form))) {
      devices[cls] = (devices[cls] ?? 0) + count * n
    }
  }
  return {
    quota,
    used: {
      ...used,
      workspaces: used.workspaces + added,
      cpu_m: used.cpu_m - held.cpu_m + (running ? count * form.cpu_m : 0),
      memory_mb: used.memory_mb - held.memory_mb + (running ? count * form.memory_mb : 0),
      gpu: used.gpu - heldGpu + (running ? count * formGpu : 0),
      storage_mb: used.storage_mb + added * form.storage_mb,
      accelerators: devices,
    },
  }
}

/**
 * The device classes, i.e. tiers, a workspace may choose from where it runs:
 * those its template names, or every class offered when it names none.
 * `where` is the worker's offer when the worker is known.
 */
export function useTiers(named: () => string[], where: () => string[] | undefined) {
  const { classes } = useAccelerators()
  return computed(() => {
    const declared = named()
    const offered = where()
    return (declared.length ? declared : classes.value.map(({ name }) => name)).filter(
      (tier) => !offered || offered.includes(tier),
    )
  })
}

/** How a device class is offered, with its price when it has one. */
export function useTierLabel() {
  const { t, locale } = useI18n()
  const { title } = useAccelerators()
  const { data: meta } = useQuery(metaQuery)
  return (tier: string) => {
    const price = meta.value?.team.prices[`gpu:${tier}`] ?? meta.value?.team.prices.gpu ?? 0
    return price
      ? t('workspace.tierPrice', { tier: title(tier), price: price.toLocaleString(locale.value) })
      : title(tier)
  }
}
