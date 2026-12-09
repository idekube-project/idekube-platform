<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import { limitPeriodValues } from '@/api/schema'
import PlanScheduleCard, { type PlanScheduleDraft } from '@/components/billing/PlanScheduleCard.vue'
import { browserTimezone, emptyExpiry, useBillingText } from '@/components/billing/text'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useDraft } from '@/composables/draft'
import { credits } from '@/lib/format'

type Plan = Schemas['PlanOut']
type LimitPeriod = Schemas['Limit']['period']

interface LimitDraft {
  period: LimitPeriod
  credits: number | null
}

interface Draft {
  name: string
  description: string
  default_for: Plan['default_for']
  max_owned_teams: number | null
  hasQuota: boolean
  quota: ResourceValues
  archive_mb: number
  tierLimits: Record<string, number | null>
  hasLimits: boolean
  limits: LimitDraft[]
  legacyAllowances: Schemas['Allowance'][]
  schedules: PlanScheduleDraft[]
}

const DEFAULT_ARCHIVE_MB = 512000
const blankQuota = (): ResourceValues => ({
  workspaces: 10,
  cpu_m: 8000,
  memory_mb: 16384,
  storage_mb: 51200,
  gpu: 0,
  bandwidth_mbps: 10000,
})

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const id = route.params.id as string | undefined

const { data: meta } = useQuery(metaQuery)
const { classes: tiers } = useAccelerators()
const { quota: quotaText, teamLimit: teamLimitText, durationText } = useBillingText()

const {
  data: plan,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/plans/{plan_id}', () => ({ params: { path: { plan_id: id! } } })),
  enabled: !!id,
})

let nextKey = 1
const makeKey = () => `sched-${nextKey++}`

function scheduleFromOut(s: Schemas['PlanCreditScheduleOut']): PlanScheduleDraft {
  return {
    key: s.id,
    id: s.id,
    name: s.name,
    description: s.description,
    enabled: s.enabled,
    cron_expr: s.cron_expr,
    timezone: s.timezone || browserTimezone,
    credits: s.credits,
    validity: s.validity_spec ? { expires_in: s.validity_spec } : emptyExpiry(),
    note: s.note,
    next_run_at: s.next_run_at,
    last_run_at: s.last_run_at,
    last_granted_teams: s.last_granted_teams,
    last_error: s.last_error,
  }
}

const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (id && !plan.value) return undefined
  const p = plan.value
  return {
    name: p?.name ?? '',
    description: p?.description ?? '',
    default_for: p?.default_for ?? '',
    max_owned_teams: p?.max_owned_teams ?? null,
    hasQuota: !!p?.quota,
    quota: p?.quota
      ? {
          workspaces: p.quota.workspaces,
          cpu_m: p.quota.cpu_m,
          memory_mb: p.quota.memory_mb,
          storage_mb: p.quota.storage_mb,
          gpu: p.quota.gpu,
          bandwidth_mbps: p.quota.bandwidth_mbps,
        }
      : blankQuota(),
    archive_mb: p?.quota?.archive_mb ?? DEFAULT_ARCHIVE_MB,
    tierLimits: { ...(p?.quota?.accelerators ?? {}) },
    hasLimits: !!p?.credit_policy && p.credit_policy.limits.length > 0,
    limits: (p?.credit_policy?.limits ?? []).map((l) => ({ period: l.period, credits: l.credits })),
    legacyAllowances: structuredClone(p?.credit_policy?.allowances ?? []),
    schedules: (p?.credit_schedules ?? []).map(scheduleFromOut),
  }
})

const scheduleErrors = reactive<Record<string, boolean>>({})
function setScheduleError(key: string, hasErr: boolean) {
  if (hasErr) scheduleErrors[key] = true
  else delete scheduleErrors[key]
}
const hasSchedulePreviewError = computed(() => Object.keys(scheduleErrors).length > 0)

const duplicateLimitPeriods = computed(() => {
  const seen = new Set<LimitPeriod>()
  const dupes = new Set<LimitPeriod>()
  if (!draft.value?.hasLimits) return dupes
  for (const limit of draft.value.limits) {
    if (seen.has(limit.period)) dupes.add(limit.period)
    else seen.add(limit.period)
  }
  return dupes
})
const hasDuplicateLimitPeriods = computed(() => duplicateLimitPeriods.value.size > 0)
const canAddLimit = computed(() => (draft.value?.limits.length ?? 0) < limitPeriodValues.length)
function periodOptionsFor(index: number) {
  const taken = new Set(
    (draft.value?.limits ?? []).filter((_, i) => i !== index).map((l) => l.period),
  )
  return limitPeriodValues.map((value) => ({
    value,
    label: t(`billing.periods.${value}`),
    disabled: taken.has(value),
  }))
}

const triedSubmit = ref(false)
const planNameBlank = computed(() => !draft.value?.name.trim())
const planNameError = computed(() =>
  draft.value && (triedSubmit.value || draft.value.name.length > 0) && planNameBlank.value
    ? t('billing.planEdit.nameRequired')
    : undefined,
)
const hasBlankScheduleName = computed(() =>
  (draft.value?.schedules ?? []).some((s) => !s.name.trim()),
)
const hasWhitespaceOnlyName = computed(
  () =>
    !!draft.value &&
    ((draft.value.name.length > 0 && !draft.value.name.trim()) ||
      draft.value.schedules.some((s) => s.name.length > 0 && !s.name.trim())),
)
const submitDisabled = computed(
  () =>
    hasSchedulePreviewError.value || hasDuplicateLimitPeriods.value || hasWhitespaceOnlyName.value,
)

function submit() {
  if (!draft.value) return
  if (planNameBlank.value || hasBlankScheduleName.value || submitDisabled.value) {
    triedSubmit.value = true
    return
  }
  save.mutate()
}

function addLimit() {
  if (!draft.value || !canAddLimit.value) return
  const used = new Set(draft.value.limits.map((l) => l.period))
  const nextPeriod = limitPeriodValues.find((p) => !used.has(p))
  if (!nextPeriod) return
  draft.value.limits.push({ period: nextPeriod, credits: 100 })
}

function removeLimit(index: number) {
  draft.value?.limits.splice(index, 1)
}

function addSchedule() {
  if (!draft.value) return
  draft.value.schedules.push({
    key: makeKey(),
    id: null,
    name: '',
    description: '',
    enabled: true,
    cron_expr: '0 0 1 * *',
    timezone: browserTimezone,
    credits: 100,
    validity: emptyExpiry(),
    note: '',
  })
}

function removeSchedule(index: number) {
  if (!draft.value) return
  const removed = draft.value.schedules.splice(index, 1)[0]
  if (removed) delete scheduleErrors[removed.key]
}

const previewQuota = computed<Schemas['Quota'] | null>(() => {
  if (!draft.value?.hasQuota) return null
  const accelerators = Object.fromEntries(
    Object.entries(draft.value.tierLimits).filter((entry): entry is [string, number] =>
      Number.isFinite(entry[1]),
    ),
  )
  return {
    workspaces: draft.value.quota.workspaces ?? 0,
    cpu_m: draft.value.quota.cpu_m ?? 0,
    memory_mb: draft.value.quota.memory_mb ?? 0,
    storage_mb: draft.value.quota.storage_mb ?? 0,
    gpu: draft.value.quota.gpu ?? 0,
    bandwidth_mbps: draft.value.quota.bandwidth_mbps ?? 0,
    archive_mb: draft.value.archive_mb,
    accelerators,
  }
})

const body = computed<Schemas['PlanIn']>(() => {
  const d = draft.value!
  const limits: Schemas['Limit'][] = d.hasLimits
    ? d.limits
        .filter(
          (l) => typeof l.credits === 'number' && Number.isFinite(l.credits) && l.credits >= 0,
        )
        .map((l) => ({ period: l.period, credits: l.credits! }))
    : []
  const includePolicy = d.hasLimits || d.legacyAllowances.length > 0
  return {
    name: d.name.trim(),
    description: d.description,
    default_for: d.default_for,
    max_owned_teams:
      d.default_for === 'shared'
        ? null
        : typeof d.max_owned_teams === 'number' && Number.isFinite(d.max_owned_teams)
          ? d.max_owned_teams
          : null,
    ...(previewQuota.value && { quota: previewQuota.value }),
    ...(includePolicy && {
      credit_policy: {
        allowances: d.legacyAllowances,
        limits,
      },
    }),
    credit_schedules: d.schedules.map((s) => ({
      ...(s.id ? { id: s.id } : {}),
      name: s.name.trim(),
      description: s.description,
      enabled: s.enabled,
      cron_expr: s.cron_expr.trim(),
      timezone: s.timezone.trim() || 'UTC',
      credits: s.credits ?? 0,
      validity_spec: s.validity.expires_in ?? '',
      note: s.note,
    })),
  }
})

const back = { name: 'billing' }
const save = useAction(
  () =>
    id
      ? unwrap(
          api.PUT('/v1/plans/{plan_id}', {
            params: { path: { plan_id: id } },
            body: body.value,
          }),
        )
      : unwrap(api.POST('/v1/plans', { body: body.value })),
  {
    invalidate: ['plans', 'teams'],
    success: () => t('billing.planSaved'),
    done: () => {
      settle()
      router.push(back)
    },
  },
)

const remove = useAction(
  () => unwrap(api.DELETE('/v1/plans/{plan_id}', { params: { path: { plan_id: id! } } })),
  {
    invalidate: ['plans', 'teams'],
    success: () => t('billing.planDeleted'),
    done: () => {
      settle()
      router.push(back)
    },
  },
)

async function confirmRemove() {
  if (!plan.value || plan.value.teams > 0) return
  if (
    await confirm({
      title: t('billing.deletePlan', { name: plan.value.name }),
      body: t('billing.deletePlanBody'),
      action: t('common.delete'),
    })
  ) {
    remove.mutate()
  }
}
</script>

<template>
  <FormPage
    :title="id ? t('billing.editPlan', { name: plan?.name ?? '' }) : t('billing.newPlan')"
    :back
    :back-label="t('nav.billing')"
    :action="id ? t('common.save') : t('billing.newPlan')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :disabled="submitDisabled"
    :error
    :retry="() => void refetch()"
    @submit="submit"
  >
    <template v-if="draft">
      <FormSection :title="t('billing.planEdit.basics')" :hint="t('billing.planEdit.basicsHint')">
        <FormField :label="t('common.name')" :error="planNameError">
          <Input v-model="draft.name" required maxlength="64" />
        </FormField>
        <FormField :label="t('common.description')" :hint="t('form.optional')">
          <Input v-model="draft.description" maxlength="1024" />
        </FormField>
        <div class="grid gap-4 sm:grid-cols-2">
          <FormField :label="t('billing.defaultFor')" :hint="t('billing.defaultForHint')">
            <OptionSelect
              v-model="draft.default_for"
              :options="[
                { value: '', label: t('billing.defaultNone') },
                { value: 'personal', label: t('billing.defaultPersonal') },
                { value: 'shared', label: t('billing.defaultShared') },
              ]"
            />
          </FormField>
          <FormField
            v-if="draft.default_for !== 'shared'"
            :label="t('billing.maxOwnedTeams')"
            :hint="t('billing.maxTeamsHint')"
          >
            <Input
              v-model="draft.max_owned_teams"
              type="number"
              min="0"
              step="1"
              :placeholder="
                t('billing.maxTeamsPlaceholder', { n: meta?.team.max_owned_teams ?? 3 })
              "
            />
          </FormField>
        </div>
      </FormSection>

      <FormSection :title="t('billing.planEdit.quota')" :hint="t('billing.planEdit.quotaHint')">
        <label class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('billing.setsQuota') }}</span>
          <Switch v-model="draft.hasQuota" />
        </label>
        <template v-if="draft.hasQuota">
          <ResourceFields
            v-model="draft.quota"
            :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
          />
          <fieldset v-if="tiers.length" class="space-y-3">
            <legend class="text-muted-foreground text-xs font-medium">
              {{ t('team.tierLimits') }}
            </legend>
            <p class="text-muted-foreground text-xs">{{ t('team.tierLimitsHint') }}</p>
            <div class="grid grid-cols-2 gap-4">
              <FormField v-for="tier in tiers" :key="tier.name" :label="tier.title || tier.name">
                <Input
                  v-model="draft.tierLimits[tier.name]"
                  type="number"
                  min="0"
                  step="1"
                  :placeholder="t('team.unlimited')"
                />
              </FormField>
            </div>
          </fieldset>
        </template>
      </FormSection>

      <FormSection
        :title="t('billing.planEdit.spendingLimits')"
        :hint="t('billing.planEdit.spendingLimitsHint')"
      >
        <label class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('billing.planEdit.setsLimits') }}</span>
          <Switch
            :model-value="draft.hasLimits"
            @update:model-value="
              (on) => {
                draft!.hasLimits = on
                if (on && draft!.limits.length === 0) addLimit()
              }
            "
          />
        </label>
        <div v-if="draft.hasLimits" class="space-y-3">
          <div
            v-for="(limit, index) in draft.limits"
            :key="index"
            class="grid grid-cols-[10rem_1fr_auto] items-center gap-3"
          >
            <OptionSelect
              v-model="limit.period"
              :aria-label="t('billing.planEdit.period')"
              :options="periodOptionsFor(index)"
            />
            <Input
              v-model="limit.credits"
              type="number"
              min="0"
              step="any"
              required
              :aria-label="t('billing.credits')"
            />
            <IconButton :label="t('common.delete')" @click="removeLimit(index)">
              <Trash2 />
            </IconButton>
          </div>
          <p v-if="hasDuplicateLimitPeriods" role="alert" class="text-destructive text-xs">
            {{ t('billing.planEdit.duplicatePeriod') }}
          </p>
          <Button v-if="canAddLimit" type="button" variant="outline" size="sm" @click="addLimit">
            <Plus />{{ t('billing.planEdit.addLimit') }}
          </Button>
        </div>

        <div
          v-if="draft.legacyAllowances.length"
          class="border-warning/40 bg-warning/10 space-y-2 rounded-lg border p-3 text-xs"
        >
          <p class="font-medium">{{ t('billing.planEdit.legacyAllowancesTitle') }}</p>
          <p class="text-muted-foreground">{{ t('billing.planEdit.legacyAllowancesHint') }}</p>
          <ul class="space-y-0.5">
            <li v-for="(a, idx) in draft.legacyAllowances" :key="idx">
              {{ t(`billing.allowance.${a.period}`, { n: credits(a.credits, locale) }) }}
            </li>
          </ul>
          <Button type="button" variant="outline" size="sm" @click="draft.legacyAllowances = []">
            {{ t('billing.planEdit.clearLegacyAllowances') }}
          </Button>
        </div>
      </FormSection>

      <FormSection
        :title="t('billing.planEdit.schedules')"
        :hint="t('billing.planEdit.schedulesHint')"
      >
        <div v-if="draft.schedules.length" class="space-y-4">
          <PlanScheduleCard
            v-for="(_, index) in draft.schedules"
            :key="draft.schedules[index]!.key"
            v-model="draft.schedules[index]!"
            :index
            :show-errors="triedSubmit"
            @remove="removeSchedule(index)"
            @preview-error="(err) => setScheduleError(draft!.schedules[index]!.key, err)"
          />
        </div>
        <p v-else class="text-muted-foreground text-sm">
          {{ t('billing.schedule.planEmpty') }}
        </p>
        <Button type="button" variant="outline" @click="addSchedule">
          <Plus />{{ t('billing.schedule.add') }}
        </Button>
      </FormSection>
    </template>

    <template v-if="draft" #aside>
      <div class="space-y-3 text-xs">
        <div class="flex flex-wrap items-center gap-1.5">
          <h3 class="text-muted-foreground font-medium">{{ t('billing.planEdit.summary') }}</h3>
          <Badge v-if="draft.default_for" variant="soft">
            {{ t(`billing.defaultBadge.${draft.default_for}`) }}
          </Badge>
        </div>
        <div class="space-y-1.5">
          <p class="text-foreground font-medium">
            {{ quotaText(previewQuota) }}
            <template v-if="draft.default_for !== 'shared' && draft.max_owned_teams != null">
              · {{ teamLimitText(draft.max_owned_teams) }}
            </template>
          </p>
          <p v-if="draft.hasLimits && draft.limits.length" class="text-muted-foreground">
            {{
              draft.limits
                .filter((l) => l.credits != null)
                .map((l) => t(`billing.limit.${l.period}`, { n: credits(l.credits ?? 0, locale) }))
                .join(' · ')
            }}
          </p>
          <div v-if="draft.schedules.length" class="space-y-1 pt-1">
            <p class="text-muted-foreground font-medium">
              {{ t('billing.planEdit.schedulesCount', draft.schedules.length) }}
            </p>
            <ul class="text-muted-foreground space-y-0.5">
              <li v-for="s in draft.schedules" :key="s.key" class="truncate">
                +{{ credits(s.credits ?? 0, locale) }} ·
                <code class="font-mono">{{ s.cron_expr }}</code>
                <template v-if="s.validity.expires_in">
                  · {{ durationText(s.validity.expires_in) }}
                </template>
                <template v-if="!s.enabled"> ({{ t('billing.schedule.paused') }})</template>
              </li>
            </ul>
          </div>
          <p v-if="plan" class="text-muted-foreground pt-1">
            {{ t('billing.teams') }}: <strong class="text-foreground">{{ plan.teams }}</strong>
          </p>
        </div>
      </div>

      <div v-if="plan" class="space-y-1.5">
        <Button
          type="button"
          variant="destructive"
          size="sm"
          class="w-full"
          :disabled="plan.teams > 0"
          :loading="remove.isPending.value"
          @click="confirmRemove"
        >
          <Trash2 />{{ t('common.delete') }}
        </Button>
        <p v-if="plan.teams > 0" class="text-muted-foreground text-xs">
          {{ t('billing.planInUseBlocked', plan.teams) }}
        </p>
      </div>
    </template>
  </FormPage>
</template>
