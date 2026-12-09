<script setup lang="ts">
import { Plus, TriangleAlert, X } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAccelerators } from '@/composables/accelerators'
import { deviceMap, freeForClass, type Held, useTierLabel } from '@/composables/resourceForm'

const rows = defineModel<Schemas['AcceleratorRequest'][]>({ required: true })
const props = defineProps<{
  tiers: string[]
  workerId?: string
  usage?: Schemas['Usage']
  held?: Held
  running?: boolean
  count?: number
}>()

const { t } = useI18n()
const { locations, description, availability, commonWorkers } = useAccelerators()
const tierLabel = useTierLabel()

const multiCluster = computed(() => (locations.value?.length ?? 0) > 1)
const totalRequested = computed(() =>
  rows.value.reduce((sum, d) => sum + (d.count > 0 ? d.count : 0), 0),
)
const heldByTier = computed(() => (props.held ? deviceMap(props.held) : {}))
const countScale = computed(() => Math.max(props.count ?? 1, 1))

function freeQuotaFor(tier: string) {
  return freeForClass(props.usage, props.held, rows.value, tier, countScale.value)
}

const availableToAdd = computed(() =>
  props.tiers.filter((tier) => {
    if (rows.value.some((r) => r.class === tier)) return false
    if (props.running && props.usage && freeQuotaFor(tier) <= 0) return false
    return true
  }),
)
const noQuotaToAdd = computed(
  () =>
    !rows.value.length &&
    props.tiers.length > 0 &&
    !!props.running &&
    !!props.usage &&
    availableToAdd.value.length === 0,
)

function optionLabel(tier: string) {
  const base = tierLabel(tier)
  const avail = availability(tier, props.workerId)
  if (!avail.clusters.length) return base
  if (props.workerId) {
    return avail.known
      ? `${base} (${t('workspace.acceleratorFree', { available: avail.available, total: avail.total })})`
      : base
  }
  if (!multiCluster.value) {
    return avail.known
      ? `${base} (${t('workspace.acceleratorFree', { available: avail.available, total: avail.total })})`
      : base
  }
  const summary = avail.clusters
    .map((c) => (c.known ? `${c.title} ${c.available}/${c.total}` : c.title))
    .join(', ')
  return `${base} — ${summary}`
}

function optionsFor(rowIndex: number) {
  const current = rows.value[rowIndex]?.class ?? ''
  const taken = new Set(rows.value.filter((_, i) => i !== rowIndex).map((r) => r.class))
  const list = [...props.tiers]
  if (current && !list.includes(current)) list.unshift(current)
  return list
    .filter((tier) => !taken.has(tier))
    .map((tier) => ({ value: tier, label: optionLabel(tier) }))
}

function maxFor(rowIndex: number) {
  const tier = rows.value[rowIndex]?.class ?? ''
  if (!props.running) {
    const other = rows.value.reduce(
      (sum, d, i) => sum + (i !== rowIndex && d.count > 0 ? d.count : 0),
      0,
    )
    return Math.max(1, 64 - other)
  }
  const free = freeQuotaFor(tier)
  const heldEach = Math.floor((heldByTier.value[tier] ?? 0) / countScale.value)
  return Math.max(heldEach, free)
}

function rowHint(rowIndex: number) {
  const tier = rows.value[rowIndex]?.class
  if (!tier) return ''
  const parts: string[] = []
  const desc = description(tier)
  if (desc) parts.push(desc)
  if (props.running && props.usage) {
    const cap = maxFor(rowIndex)
    parts.push(t('resources.available', { amount: String(cap) }))
  }
  const avail = availability(tier, props.workerId)
  if (avail.clusters.length && (avail.known || multiCluster.value)) {
    const clusterText = avail.clusters
      .map((c) =>
        c.known
          ? `${c.title}: ${t('workspace.acceleratorFree', { available: c.available, total: c.total })}`
          : c.title,
      )
      .join(' · ')
    parts.push(clusterText)
  }
  return parts.join(' · ')
}

const unofferedClass = (tier: string) => !!tier && !props.tiers.includes(tier)
const overQuota = (rowIndex: number) =>
  !!props.running && !!props.usage && (rows.value[rowIndex]?.count ?? 0) > maxFor(rowIndex)

const noCommonCluster = computed(() => {
  if (props.workerId || !multiCluster.value) return false
  const chosen = rows.value.map((r) => r.class).filter(Boolean)
  if (chosen.length <= 1) return false
  return commonWorkers(chosen).length === 0
})

function add() {
  const next = availableToAdd.value[0]
  if (!next) return
  rows.value.push({ class: next, count: 1 })
}

function setCount(index: number, value: string | number | null) {
  const row = rows.value[index]
  if (!row) return
  row.count =
    typeof value === 'number' && Number.isFinite(value) ? Math.max(1, Math.round(value)) : 1
}
</script>

<template>
  <div class="space-y-3">
    <div class="flex items-center justify-between gap-2">
      <div>
        <span class="text-sm leading-snug font-medium">{{ t('workspace.accelerators') }}</span>
        <p class="text-muted-foreground text-xs">{{ t('workspace.acceleratorsHint') }}</p>
      </div>
      <Button
        v-if="availableToAdd.length && totalRequested < 64"
        type="button"
        variant="outline"
        size="sm"
        @click="add"
      >
        <Plus />{{ t('workspace.addAccelerator') }}
      </Button>
    </div>

    <p v-if="!rows.length" class="text-muted-foreground text-sm">
      {{ t(noQuotaToAdd ? 'workspace.noAcceleratorQuota' : 'workspace.noAccelerators') }}
    </p>

    <div v-else class="space-y-2.5">
      <div v-for="(device, index) in rows" :key="`${index}-${device.class}`" class="space-y-1">
        <div class="grid grid-cols-[1fr_6.5rem_auto] items-center gap-2">
          <OptionSelect
            v-model="device.class"
            :aria-label="t('workspace.acceleratorType')"
            :options="optionsFor(index)"
          />
          <Input
            type="number"
            :model-value="device.count"
            :min="1"
            :max="maxFor(index)"
            step="1"
            required
            :aria-label="t('workspace.acceleratorCount')"
            @update:model-value="(v) => setCount(index, v)"
          />
          <IconButton :label="t('form.remove')" @click="rows.splice(index, 1)">
            <X />
          </IconButton>
        </div>
        <p
          v-if="unofferedClass(device.class)"
          class="text-warning flex items-center gap-1.5 text-xs"
        >
          <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
          {{ t('workspace.acceleratorUnoffered') }}
        </p>
        <p
          v-else-if="overQuota(index)"
          role="alert"
          class="text-destructive flex items-center gap-1.5 text-xs"
        >
          <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
          {{ t('workspace.acceleratorQuotaExceeded', { available: maxFor(index) }) }}
        </p>
        <p v-else-if="rowHint(index)" class="text-muted-foreground text-xs">
          {{ rowHint(index) }}
        </p>
      </div>
    </div>

    <p
      v-if="noCommonCluster"
      class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-2.5 text-xs"
      role="note"
    >
      <TriangleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
      {{ t('workspace.acceleratorsNoCommonWorker') }}
    </p>
  </div>
</template>
