<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import Meter from '@/components/common/Meter.vue'
import { useAccelerators } from '@/composables/accelerators'
import { cores, size } from '@/lib/format'

const props = defineProps<{
  usage: Schemas['Usage']
  only?: readonly (keyof Schemas['Quota'])[]
  teamLimit?: Schemas['TeamLimit'] | null
}>()
const { t, locale } = useI18n()
const { title } = useAccelerators()

// One meter per device class with a limit of its own.
const tiers = computed(() => {
  const { used, quota } = props.usage
  if (props.only && !props.only.includes('gpu')) return []
  return Object.entries(quota.accelerators ?? {}).map(([name, limit]) => ({
    key: name,
    label: `${t('resources.gpu')} · ${title(name)}`,
    used: used.accelerators?.[name] ?? 0,
    limit,
  }))
})

const meters = computed(() => {
  const { used, quota } = props.usage
  const pair = (a: string, b: string) => `${a} / ${b}`
  return [
    { key: 'workspaces', text: pair(String(used.workspaces), String(quota.workspaces)) },
    {
      key: 'cpu_m',
      text: `${pair(cores(used.cpu_m, locale.value), cores(quota.cpu_m, locale.value))} vCPU`,
    },
    {
      key: 'memory_mb',
      text: pair(size(used.memory_mb, locale.value), size(quota.memory_mb, locale.value)),
    },
    {
      key: 'storage_mb',
      text: pair(size(used.storage_mb, locale.value), size(quota.storage_mb, locale.value)),
    },
    { key: 'gpu', text: pair(String(used.gpu), String(quota.gpu)) },
  ] as const
})
const shown = computed(() =>
  meters.value.filter(({ key }) =>
    props.only
      ? props.only.includes(key)
      : key !== 'gpu' || props.usage.quota.gpu || props.usage.used.gpu,
  ),
)
</script>

<template>
  <div class="grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-x-6 gap-y-3">
    <Meter
      v-for="meter in shown"
      :key="meter.key"
      :label="t(`resources.${meter.key}`)"
      :used="usage.used[meter.key] ?? 0"
      :limit="usage.quota[meter.key] ?? 0"
      :text="meter.text"
    />
    <Meter
      v-for="tier in tiers"
      :key="tier.key"
      :label="tier.label"
      :used="tier.used"
      :limit="tier.limit"
      :text="`${tier.used} / ${tier.limit}`"
    />
    <Meter
      v-if="teamLimit && !only"
      :label="t('resources.teams')"
      :used="teamLimit.owned"
      :limit="teamLimit.limit"
      :text="`${teamLimit.owned} / ${teamLimit.limit}`"
    />
  </div>
</template>
