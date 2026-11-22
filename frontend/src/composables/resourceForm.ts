import { computed } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import { useAccelerators } from './accelerators'

type Usage = Schemas['Usage']

/** The least a workspace runs with, as the API takes it. */
export const workspaceFloor = { cpu_m: 100, memory_mb: 128 } as const

/** What workspaces being changed hold now, counted as free while they are. */
export interface Held {
  cpu_m: number
  memory_mb: number
  gpu: number
  accelerator: string
}

/**
 * What each of count workspaces may run with at most, of what a team has
 * left: what those being changed hold counts as free.
 */
export function freeEach(usage: Usage | undefined, held: Held, tier: string, count = 1) {
  if (!usage) return undefined
  const { quota, used } = usage
  const each = (left: number) => Math.floor(left / Math.max(count, 1))
  const tierLimit = quota.accelerators?.[tier]
  const tierFree =
    tierLimit === undefined
      ? Infinity
      : tierLimit - (used.accelerators?.[tier] ?? 0) + (held.accelerator === tier ? held.gpu : 0)
  return {
    cpu_m: each(quota.cpu_m - used.cpu_m + held.cpu_m),
    memory_mb: each(quota.memory_mb - used.memory_mb + held.memory_mb),
    gpu: each(Math.min(quota.gpu - used.gpu + held.gpu, tierFree)),
    storage_mb: each(quota.storage_mb - used.storage_mb),
  }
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
  const now = (key: 'cpu_m' | 'memory_mb' | 'gpu') =>
    used[key] - held[key] + (running ? count * form[key] : 0)
  const devices = { ...used.accelerators }
  if (held.gpu) devices[held.accelerator] = (devices[held.accelerator] ?? 0) - held.gpu
  if (running && form.gpu && form.accelerator)
    devices[form.accelerator] = (devices[form.accelerator] ?? 0) + count * form.gpu
  return {
    quota,
    used: {
      ...used,
      workspaces: used.workspaces + added,
      cpu_m: now('cpu_m'),
      memory_mb: now('memory_mb'),
      gpu: now('gpu'),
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
