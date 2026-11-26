<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'
import ExpiryPicker from './ExpiryPicker.vue'
import { emptyExpiry, type ExpiryValue } from './text'

type Schedule = Schemas['CreditScheduleOut']
type TargetKind = Schemas['CreditScheduleIn']['target_kind']

const TARGET_KINDS: TargetKind[] = ['team', 'plan', 'all_personal', 'all_shared', 'all_teams']
const CRON_PRESETS = [
  { key: 'daily', expr: '0 0 * * *' },
  { key: 'weekly', expr: '0 0 * * 1' },
  { key: 'monthly', expr: '0 0 1 * *' },
  { key: 'yearly', expr: '0 0 1 1 *' },
] as const

const browserTimezone = (() => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
})()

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

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ schedule?: Schedule }>()
const { t, locale } = useI18n()

const form = reactive({
  name: '',
  description: '',
  enabled: true,
  target_kind: 'all_personal' as TargetKind,
  target_team_id: '',
  target_plan_id: '',
  cron_expr: '0 0 1 * *',
  timezone: browserTimezone,
  credits: null as number | null,
  validity: emptyExpiry() as ExpiryValue,
  note: '',
})

watch(open, (now) => {
  if (!now) return
  const s = props.schedule
  Object.assign(form, {
    name: s?.name ?? '',
    description: s?.description ?? '',
    enabled: s?.enabled ?? true,
    target_kind: s?.target_kind ?? 'all_personal',
    target_team_id: s?.target_team_id ?? '',
    target_plan_id: s?.target_plan_id ?? '',
    cron_expr: s?.cron_expr ?? '0 0 1 * *',
    timezone: s?.timezone || browserTimezone,
    credits: s?.credits ?? null,
    validity: s?.validity_spec ? { expires_in: s.validity_spec } : emptyExpiry(),
    note: s?.note ?? '',
  })
})

const { data: teamsPage } = useQuery({
  ...apiQuery('/v1/teams', () => ({ params: { query: { all: true, limit: 500 } } })),
  enabled: () => open.value && form.target_kind === 'team',
})
const { data: plans } = useQuery({
  ...apiQuery('/v1/plans'),
  enabled: () => open.value && form.target_kind === 'plan',
})

const teamItems = computed<TeamPickerItem[]>(() => {
  const items: TeamPickerItem[] = (teamsPage.value?.items ?? []).map((team) => ({
    id: team.id,
    name: team.name,
    personal: team.personal,
    label: team.personal ? t('team.personalOf', { name: team.name }) : team.name,
  }))
  const curId = props.schedule?.target_team_id
  if (curId && !items.some((item) => item.id === curId)) {
    items.unshift({ id: curId, name: props.schedule?.target_team_name ?? curId })
  }
  return items
})

const preview = useQuery({
  ...apiQuery('/v1/billing/schedules/preview', () => ({
    params: {
      query: {
        cron: form.cron_expr.trim(),
        timezone: form.timezone.trim() || 'UTC',
        count: 5,
      },
    },
  })),
  enabled: () => open.value && form.cron_expr.trim().length > 0,
  retry: false,
})

const missingTarget = computed(
  () =>
    (form.target_kind === 'team' && !form.target_team_id) ||
    (form.target_kind === 'plan' && !form.target_plan_id),
)

const body = computed<Schemas['CreditScheduleIn']>(() => ({
  name: form.name.trim(),
  description: form.description,
  enabled: form.enabled,
  target_kind: form.target_kind,
  target_team_id: form.target_kind === 'team' ? form.target_team_id || null : null,
  target_plan_id: form.target_kind === 'plan' ? form.target_plan_id || null : null,
  cron_expr: form.cron_expr.trim(),
  timezone: form.timezone.trim() || 'UTC',
  credits: form.credits ?? 0,
  validity_spec: form.validity.expires_in ?? '',
  note: form.note,
}))

const save = useAction(
  () =>
    props.schedule
      ? unwrap(
          api.PUT('/v1/billing/schedules/{schedule_id}', {
            params: { path: { schedule_id: props.schedule.id } },
            body: body.value,
          }),
        )
      : unwrap(api.POST('/v1/billing/schedules', { body: body.value })),
  {
    invalidate: ['billing'],
    success: () => t('billing.schedule.saved'),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="
      schedule
        ? t('billing.schedule.editTitle', { name: schedule.name })
        : t('billing.schedule.new')
    "
    :action="t('common.save')"
    :loading="save.isPending.value"
    :disabled="missingTarget || !!preview.error.value"
    @submit="save.mutate()"
  >
    <FormField :label="t('common.name')">
      <Input v-model="form.name" required maxlength="128" />
    </FormField>
    <FormField :label="t('common.description')" :hint="t('form.optional')">
      <Input v-model="form.description" maxlength="1024" />
    </FormField>
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('billing.schedule.enabled') }}</span>
      <Switch v-model="form.enabled" />
    </label>

    <FormField :label="t('billing.schedule.target')">
      <OptionSelect
        v-model="form.target_kind"
        :options="
          TARGET_KINDS.map((value) => ({ value, label: t(`billing.schedule.targets.${value}`) }))
        "
      />
    </FormField>
    <FormField v-if="form.target_kind === 'team'" :label="t('billing.team')">
      <TeamPicker
        :teams="teamItems"
        :selected-id="form.target_team_id"
        :placeholder="t('billing.schedule.pickTeam')"
        @select="(id) => (form.target_team_id = id)"
      />
    </FormField>
    <FormField v-else-if="form.target_kind === 'plan'" :label="t('billing.plan')">
      <OptionSelect
        v-model="form.target_plan_id"
        :placeholder="t('billing.pickPlan')"
        :options="(plans ?? []).map((p) => ({ value: p.id, label: p.name }))"
      />
    </FormField>

    <FormField :label="t('billing.schedule.cron')" :hint="t('billing.schedule.cronHint')">
      <div class="space-y-2">
        <div class="flex flex-wrap gap-1.5">
          <Button
            v-for="preset in CRON_PRESETS"
            :key="preset.key"
            type="button"
            size="sm"
            :variant="form.cron_expr.trim() === preset.expr ? 'secondary' : 'outline'"
            @click="form.cron_expr = preset.expr"
          >
            {{ t(`billing.schedule.presets.${preset.key}`) }}
          </Button>
        </div>
        <Input
          v-model="form.cron_expr"
          required
          maxlength="128"
          placeholder="0 0 1 * *"
          class="font-mono"
        />
      </div>
    </FormField>
    <FormField :label="t('billing.schedule.timezone')" :hint="t('billing.schedule.timezoneHint')">
      <Input
        v-model="form.timezone"
        list="billing-schedule-tz-list"
        required
        maxlength="64"
        placeholder="UTC"
      />
      <datalist id="billing-schedule-tz-list">
        <option v-for="tz in COMMON_TIMEZONES" :key="tz" :value="tz" />
      </datalist>
    </FormField>

    <div
      v-if="form.cron_expr.trim()"
      class="border-border bg-muted/40 space-y-1.5 rounded-lg border px-3 py-2.5 text-xs"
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

    <FormField :label="t('billing.credits')">
      <Input v-model="form.credits" type="number" min="0.001" step="any" required />
    </FormField>
    <FormField :label="t('billing.validityLabel')" :hint="t('billing.schedule.validityHint')">
      <ExpiryPicker v-model="form.validity" relative-only />
    </FormField>
    <FormField :label="t('team.note')" :hint="t('form.optional')">
      <Input v-model="form.note" maxlength="512" />
    </FormField>
  </FormDialog>
</template>
