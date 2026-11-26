<script setup lang="ts">
import { computed, ref, toRaw, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Input } from '@/components/ui/input'
import {
  EXPIRY_PRESETS,
  EXPIRY_UNITS,
  parseRelativeSpec,
  useBillingText,
  type ExpiryPreset,
  type ExpiryUnit,
  type ExpiryValue,
} from './text'

const model = defineModel<ExpiryValue>({ required: true })
const props = withDefaults(
  defineProps<{
    /** When true, only relative durations (and optionally permanent) are offered. */
    relativeOnly?: boolean
    /** When true, permanent is omitted so an expiration must be picked. */
    required?: boolean
  }>(),
  { relativeOnly: false, required: false },
)

const { t } = useI18n()
const { durationText } = useBillingText()

type Mode = 'permanent' | ExpiryPreset | 'custom_duration' | 'custom_date'

const mode = ref<Mode>(props.required ? '7d' : 'permanent')
const amount = ref<number | string>(7)
const unit = ref<ExpiryUnit>('d')
const localDateTime = ref('')

// Track the last value emitted by this picker so external resets sync cleanly
// while in-progress edits (including preset-matching or temporarily blank custom
// inputs) never snap the active mode back.
let lastEmittedRef: ExpiryValue | undefined
let lastEmittedKey = ''
const valueKey = (v: ExpiryValue | undefined) => `${v?.expires_in ?? ''}|${v?.expires_at ?? ''}`

function toLocalDateTimeInput(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function defaultLocalDateTime(): string {
  const tomorrow = new Date(Date.now() + 24 * 60 * 60 * 1000)
  tomorrow.setSeconds(0, 0)
  return toLocalDateTimeInput(tomorrow.toISOString())
}

const minLocalDateTime = computed(() => {
  const soon = new Date(Date.now() + 60 * 1000)
  return toLocalDateTimeInput(soon.toISOString())
})

function syncFromModel(val: ExpiryValue | undefined) {
  if (val?.expires_at && !props.relativeOnly) {
    mode.value = 'custom_date'
    localDateTime.value = toLocalDateTimeInput(val.expires_at)
    return
  }
  if (val?.expires_in) {
    const spec = val.expires_in.trim().toLowerCase()
    if ((EXPIRY_PRESETS as readonly string[]).includes(spec)) {
      mode.value = spec as ExpiryPreset
      return
    }
    const parsed = parseRelativeSpec(spec)
    if (parsed) {
      mode.value = 'custom_duration'
      amount.value = parsed.amount
      unit.value = parsed.unit
      return
    }
  }
  if (props.required) {
    mode.value = '7d'
    emitCurrent()
  } else {
    mode.value = 'permanent'
  }
}

function emitCurrent() {
  let next: ExpiryValue
  if (mode.value === 'permanent') {
    next = {}
  } else if (mode.value === 'custom_duration') {
    const raw = typeof amount.value === 'number' ? amount.value : Number(amount.value)
    const n = Number.isFinite(raw) ? Math.floor(raw) : 0
    next = n >= 1 ? { expires_in: `${n}${unit.value}` } : {}
  } else if (mode.value === 'custom_date') {
    const parsed = localDateTime.value ? new Date(localDateTime.value) : null
    next = parsed && !Number.isNaN(parsed.getTime()) ? { expires_at: parsed.toISOString() } : {}
  } else {
    next = { expires_in: mode.value }
  }
  lastEmittedRef = next
  lastEmittedKey = valueKey(next)
  model.value = next
}

watch(
  () => model.value,
  (val) => {
    if (toRaw(val) === lastEmittedRef && valueKey(val) === lastEmittedKey) return
    syncFromModel(val)
  },
  { immediate: true, deep: true },
)

function onModeChange(next: string) {
  mode.value = next as Mode
  if (mode.value === 'custom_date' && !localDateTime.value) {
    localDateTime.value = defaultLocalDateTime()
  }
  if (mode.value === 'custom_duration') {
    const raw = typeof amount.value === 'number' ? amount.value : Number(amount.value)
    if (!Number.isFinite(raw) || raw < 1) amount.value = 7
  }
  emitCurrent()
}

watch([amount, unit, localDateTime], () => {
  if (mode.value === 'custom_duration' || mode.value === 'custom_date') emitCurrent()
})

const modeOptions = computed(() => [
  ...(props.required ? [] : [{ value: 'permanent', label: t('billing.validity.permanent') }]),
  ...EXPIRY_PRESETS.map((preset) => ({ value: preset, label: durationText(preset) })),
  { value: 'custom_duration', label: t('billing.expiry.customDuration') },
  ...(props.relativeOnly ? [] : [{ value: 'custom_date', label: t('billing.expiry.customDate') }]),
])

const unitOptions = computed(() =>
  EXPIRY_UNITS.map((u) => ({ value: u, label: t(`billing.expiry.units.${u}`) })),
)
</script>

<template>
  <div class="space-y-2">
    <OptionSelect
      :model-value="mode"
      :aria-label="t('billing.validityLabel')"
      :options="modeOptions"
      @update:model-value="onModeChange"
    />
    <div v-if="mode === 'custom_duration'" class="grid grid-cols-[1fr_9rem] gap-2">
      <Input
        v-model="amount"
        type="number"
        min="1"
        max="10000"
        step="1"
        required
        :aria-label="t('billing.expiry.amount')"
      />
      <OptionSelect v-model="unit" :aria-label="t('billing.expiry.unit')" :options="unitOptions" />
    </div>
    <Input
      v-else-if="mode === 'custom_date'"
      v-model="localDateTime"
      type="datetime-local"
      :min="minLocalDateTime"
      required
      :aria-label="t('billing.expiry.exactDate')"
    />
  </div>
</template>
