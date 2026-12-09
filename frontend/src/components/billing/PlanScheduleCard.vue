<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { Trash2 } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'
import ExpiryPicker from './ExpiryPicker.vue'
import { browserTimezone, type ExpiryValue } from './text'

export interface PlanScheduleDraft {
  key: string
  id?: string | null
  name: string
  description: string
  enabled: boolean
  cron_expr: string
  timezone: string
  credits: number | null
  validity: ExpiryValue
  note: string
  next_run_at?: string | null
  last_run_at?: string | null
  last_granted_teams?: number
  last_error?: string
}

const COMMON_TIMEZONES = Array.from(
  new Set([
    'UTC',
    browserTimezone,
    'Asia/Shanghai',
    'Asia/Tokyo',
    'Asia/Singapore',
    'Europe/London',
    'Europe/Paris',
    'America/New_York',
    'America/Los_Angeles',
  ]),
)

const CRON_PRESETS = [
  { key: 'daily', expr: '0 0 * * *' },
  { key: 'weekly', expr: '0 0 * * 1' },
  { key: 'monthly', expr: '0 0 1 * *' },
  { key: 'yearly', expr: '0 0 1 1 *' },
] as const

const schedule = defineModel<PlanScheduleDraft>({ required: true })
const props = defineProps<{ index: number; showErrors?: boolean }>()
const emit = defineEmits<{ remove: []; previewError: [hasError: boolean] }>()

const { t, locale } = useI18n()
const tzListId = computed(() => `plan-sched-tz-${schedule.value.key}`)
const nameError = computed(() =>
  (props.showErrors || schedule.value.name.length > 0) && !schedule.value.name.trim()
    ? t('billing.planEdit.nameRequired')
    : undefined,
)

const cronExpr = computed(() => schedule.value.cron_expr.trim())
const timezone = computed(() => schedule.value.timezone.trim() || 'UTC')
const debouncedCron = refDebounced(cronExpr, 300)
const debouncedTimezone = refDebounced(timezone, 300)

const preview = useQuery({
  ...apiQuery('/v1/billing/schedules/preview', () => ({
    params: {
      query: {
        cron: debouncedCron.value,
        timezone: debouncedTimezone.value,
        count: 5,
      },
    },
  })),
  enabled: () => debouncedCron.value.length > 0,
  retry: false,
})

watch(
  () => debouncedCron.value.length > 0 && !!preview.error.value,
  (hasErr) => emit('previewError', hasErr),
  { immediate: true },
)
</script>

<template>
  <div class="border-border bg-muted/20 space-y-4 rounded-xl border p-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <span class="text-sm font-semibold">
          {{ schedule.name.trim() || t('billing.schedule.ruleIndex', { n: props.index + 1 }) }}
        </span>
        <Badge :variant="schedule.enabled ? 'soft' : 'muted'">
          {{ t(schedule.enabled ? 'billing.schedule.active' : 'billing.schedule.paused') }}
        </Badge>
      </div>
      <div class="flex items-center gap-3">
        <label class="flex items-center gap-2 text-xs">
          <span class="text-muted-foreground">{{ t('billing.schedule.enabled') }}</span>
          <Switch v-model="schedule.enabled" />
        </label>
        <IconButton :label="t('common.delete')" @click="emit('remove')">
          <Trash2 />
        </IconButton>
      </div>
    </div>

    <div class="grid gap-4 sm:grid-cols-2">
      <FormField :label="t('common.name')" :error="nameError">
        <Input v-model="schedule.name" required maxlength="128" />
      </FormField>
      <FormField :label="t('team.note')" :hint="t('form.optional')">
        <Input v-model="schedule.note" maxlength="512" />
      </FormField>
    </div>

    <div class="grid gap-4 sm:grid-cols-2">
      <FormField :label="t('billing.credits')">
        <Input v-model="schedule.credits" type="number" min="0.001" step="any" required />
      </FormField>
      <FormField :label="t('billing.validityLabel')" :hint="t('billing.schedule.validityHint')">
        <ExpiryPicker v-model="schedule.validity" relative-only />
      </FormField>
    </div>

    <FormField :label="t('billing.schedule.cron')" :hint="t('billing.schedule.cronHint')">
      <div class="space-y-2">
        <div class="flex flex-wrap gap-1.5">
          <Button
            v-for="preset in CRON_PRESETS"
            :key="preset.key"
            type="button"
            size="sm"
            :variant="schedule.cron_expr.trim() === preset.expr ? 'secondary' : 'outline'"
            @click="schedule.cron_expr = preset.expr"
          >
            {{ t(`billing.schedule.presets.${preset.key}`) }}
          </Button>
        </div>
        <div class="grid gap-3 sm:grid-cols-[1fr_14rem]">
          <Input
            v-model="schedule.cron_expr"
            required
            maxlength="128"
            placeholder="0 0 1 * *"
            class="font-mono"
          />
          <Input
            v-model="schedule.timezone"
            :list="tzListId"
            required
            maxlength="64"
            placeholder="UTC"
            :aria-label="t('billing.schedule.timezone')"
          />
          <datalist :id="tzListId">
            <option v-for="tz in COMMON_TIMEZONES" :key="tz" :value="tz" />
          </datalist>
        </div>
      </div>
    </FormField>

    <div
      v-if="schedule.cron_expr.trim()"
      class="border-border bg-background/70 space-y-1.5 rounded-lg border px-3 py-2.5 text-xs"
    >
      <p class="font-medium">{{ t('billing.schedule.nextRuns') }}</p>
      <p v-if="preview.error.value" class="text-destructive">
        {{ errorText(preview.error.value) }}
      </p>
      <ul
        v-else-if="preview.data.value?.next_runs?.length"
        class="text-muted-foreground space-y-0.5"
      >
        <li v-for="run in preview.data.value.next_runs" :key="run" class="tabular-nums">
          {{ dateTime(run, locale) }}
        </li>
      </ul>
    </div>

    <div
      v-if="schedule.id && (schedule.next_run_at || schedule.last_run_at || schedule.last_error)"
      class="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs"
    >
      <span v-if="schedule.next_run_at && schedule.enabled">
        {{ t('billing.schedule.nextRun', { when: dateTime(schedule.next_run_at, locale) }) }}
      </span>
      <span v-if="schedule.last_run_at">
        {{
          t('billing.schedule.lastRun', {
            when: dateTime(schedule.last_run_at, locale),
            n: schedule.last_granted_teams ?? 0,
          })
        }}
      </span>
      <span v-if="schedule.last_error" class="text-destructive">
        {{ schedule.last_error }}
      </span>
    </div>
  </div>
</template>
