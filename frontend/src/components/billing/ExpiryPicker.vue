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
type PickerState =
  | { mode: 'permanent' }
  | { mode: ExpiryPreset }
  | { mode: 'custom_duration'; amount: number | string; unit: ExpiryUnit }
  | { mode: 'custom_date'; localDateTime: string }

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

function parseModel(val: ExpiryValue | undefined): { state: PickerState; normalized: boolean } {
  if (val?.expires_at && !props.relativeOnly) {
    return {
      state: { mode: 'custom_date', localDateTime: toLocalDateTimeInput(val.expires_at) },
      normalized: false,
    }
  }
  if (val?.expires_in) {
    const spec = val.expires_in.trim().toLowerCase()
    if ((EXPIRY_PRESETS as readonly string[]).includes(spec)) {
      return { state: { mode: spec as ExpiryPreset }, normalized: false }
    }
    const parsed = parseRelativeSpec(spec)
    if (parsed) {
      return {
        state: { mode: 'custom_duration', amount: parsed.amount, unit: parsed.unit },
        normalized: false,
      }
    }
  }
  if (props.required) {
    return { state: { mode: '7d' }, normalized: true }
  }
  return { state: { mode: 'permanent' }, normalized: false }
}

function serializeState(current: PickerState): ExpiryValue {
  if (current.mode === 'permanent') return {}
  if (current.mode === 'custom_duration') {
    const raw = typeof current.amount === 'number' ? current.amount : Number(current.amount)
    const n = Number.isFinite(raw) ? Math.floor(raw) : 0
    return n >= 1 ? { expires_in: `${n}${current.unit}` } : {}
  }
  if (current.mode === 'custom_date') {
    const parsed = current.localDateTime ? new Date(current.localDateTime) : null
    return parsed && !Number.isNaN(parsed.getTime()) ? { expires_at: parsed.toISOString() } : {}
  }
  return { expires_in: current.mode }
}

const state = ref<PickerState>(props.required ? { mode: '7d' } : { mode: 'permanent' })
// Reference to the last object emitted by this picker so our own emissions echo back
// without snapping active custom modes, while parent resets (a new object) re-parse cleanly.
let emitted: ExpiryValue | undefined

function commit(nextState: PickerState) {
  state.value = nextState
  const next = serializeState(nextState)
  emitted = next
  model.value = next
}

watch(
  () => model.value,
  (val) => {
    if (toRaw(val) === emitted) return
    const parsed = parseModel(val)
    if (parsed.normalized) commit(parsed.state)
    else state.value = parsed.state
  },
  { immediate: true },
)

function onModeChange(next: string) {
  const mode = next as Mode
  if (mode === 'permanent') {
    commit({ mode: 'permanent' })
  } else if (mode === 'custom_duration') {
    const prev = state.value.mode === 'custom_duration' ? state.value : null
    const raw = prev ? Number(prev.amount) : 7
    commit({
      mode: 'custom_duration',
      amount: Number.isFinite(raw) && raw >= 1 ? raw : 7,
      unit: prev?.unit ?? 'd',
    })
  } else if (mode === 'custom_date') {
    const prev = state.value.mode === 'custom_date' ? state.value.localDateTime : ''
    commit({ mode: 'custom_date', localDateTime: prev || defaultLocalDateTime() })
  } else {
    commit({ mode })
  }
}

function setAmount(next: number | string | null) {
  if (state.value.mode !== 'custom_duration') return
  commit({ ...state.value, amount: next ?? '' })
}

function setUnit(next: string) {
  if (state.value.mode !== 'custom_duration') return
  commit({ ...state.value, unit: next as ExpiryUnit })
}

function setLocalDateTime(next: string | number | null) {
  if (state.value.mode !== 'custom_date') return
  commit({ mode: 'custom_date', localDateTime: next == null ? '' : String(next) })
}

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
      :model-value="state.mode"
      :aria-label="t('billing.validityLabel')"
      :options="modeOptions"
      @update:model-value="onModeChange"
    />
    <div v-if="state.mode === 'custom_duration'" class="grid grid-cols-[1fr_9rem] gap-2">
      <Input
        :model-value="state.amount"
        type="number"
        min="1"
        max="10000"
        step="1"
        required
        :aria-label="t('billing.expiry.amount')"
        @update:model-value="setAmount"
      />
      <OptionSelect
        :model-value="state.unit"
        :aria-label="t('billing.expiry.unit')"
        :options="unitOptions"
        @update:model-value="setUnit"
      />
    </div>
    <Input
      v-else-if="state.mode === 'custom_date'"
      :model-value="state.localDateTime"
      type="datetime-local"
      :min="minLocalDateTime"
      required
      :aria-label="t('billing.expiry.exactDate')"
      @update:model-value="setLocalDateTime"
    />
  </div>
</template>
