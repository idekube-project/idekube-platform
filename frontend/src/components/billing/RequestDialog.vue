<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Package } from 'lucide-vue-next'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { useBillingText } from './text'

type Kind = Schemas['RequestIn']['kind']
const QUOTA_KEYS = [
  'workspaces',
  'cpu_m',
  'memory_mb',
  'storage_mb',
  'gpu',
  'bandwidth_mbps',
] as const
const open = defineModel<boolean>('open', { required: true })
// The team asking, with what it has now to start from.
const props = defineProps<{
  teamId: string
  quota: Schemas['Quota']
  teamLimit?: Schemas['TeamLimit'] | null
  initialKind?: Kind
}>()
const { t } = useI18n()
const { can } = useMe()
const { quota: quotaText, teamLimit: teamLimitText, policy, schedulesSummary } = useBillingText()

const {
  data: plans,
  isFetched: plansFetched,
  error: plansError,
  refetch: refetchPlans,
} = useQuery({ ...apiQuery('/v1/plans'), enabled: open })
const { data: pendingRequests } = useQuery({
  ...apiQuery('/v1/teams/{team_id}/requests', () => ({
    params: { path: { team_id: props.teamId }, query: { status: 'pending', limit: 1 } },
  })),
  enabled: () => open.value && !!props.teamId,
})
const hasPendingRequest = computed(() => (pendingRequests.value?.total ?? 0) > 0)

const form = reactive({
  kind: 'credits' as Kind,
  plan_id: '',
  quota: {} as ResourceValues,
  max_owned_teams: null as number | null,
  credits: null as number | null,
  reason: '',
})
watch(open, (now) => {
  if (now)
    Object.assign(form, {
      kind: props.initialKind ?? 'credits',
      plan_id: '',
      quota: { ...props.quota },
      max_owned_teams: props.teamLimit?.limit ?? null,
      credits: null,
      reason: '',
    })
})
const submitDisabled = computed(
  () =>
    hasPendingRequest.value ||
    !form.reason.trim() ||
    (form.kind === 'plan' && !form.plan_id) ||
    (form.kind === 'credits' &&
      !(typeof form.credits === 'number' && Number.isFinite(form.credits) && form.credits > 0)),
)
function quotaRequestBody(): Partial<Schemas['RequestIn']> {
  const quotaChanged = QUOTA_KEYS.some((k) => (form.quota[k] ?? 0) !== (props.quota[k] ?? 0))
  const teamsRequested =
    props.teamLimit != null &&
    typeof form.max_owned_teams === 'number' &&
    Number.isFinite(form.max_owned_teams) &&
    form.max_owned_teams !== props.teamLimit.limit
  if (teamsRequested && !quotaChanged) {
    return { max_owned_teams: form.max_owned_teams }
  }
  return {
    quota: { ...form.quota, accelerators: props.quota.accelerators } as Schemas['Quota'],
    ...(teamsRequested && { max_owned_teams: form.max_owned_teams }),
  }
}
const ask = useAction(
  () =>
    unwrap(
      api.POST('/v1/teams/{team_id}/requests', {
        params: { path: { team_id: props.teamId } },
        body: {
          kind: form.kind,
          reason: form.reason.trim(),
          ...(form.kind === 'plan' && { plan_id: form.plan_id }),
          ...(form.kind === 'credits' && { credits: form.credits ?? 0 }),
          ...(form.kind === 'quota' && quotaRequestBody()),
        },
      }),
    ),
  {
    invalidate: ['teams', 'requests'],
    success: () => t('billing.asked'),
    done: () => (open.value = false),
  },
)
const chosen = () => plans.value?.find((p) => p.id === form.plan_id)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="t('billing.ask')"
    :action="t('billing.send')"
    :loading="ask.isPending.value"
    :disabled="submitDisabled"
    @submit="!submitDisabled && ask.mutate()"
  >
    <div
      v-if="hasPendingRequest"
      role="alert"
      class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-3 text-sm"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <p>{{ t('billing.pendingRequestExists') }}</p>
    </div>

    <FormField :label="t('billing.what')">
      <OptionSelect
        v-model="form.kind"
        :disabled="hasPendingRequest"
        :options="
          (['credits', 'quota', 'plan'] as const).map((value) => ({
            value,
            label: t(`billing.kinds.${value}`),
          }))
        "
      />
    </FormField>
    <template v-if="form.kind === 'credits'">
      <FormField :label="t('billing.credits')">
        <Input
          v-model="form.credits"
          type="number"
          min="1"
          step="any"
          required
          :disabled="hasPendingRequest"
        />
      </FormField>
    </template>
    <template v-else-if="form.kind === 'quota'">
      <ResourceFields
        v-model="form.quota"
        :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
      />
      <FormField
        v-if="teamLimit"
        :label="t('billing.maxOwnedTeams')"
        :hint="
          t('billing.maxOwnedTeamsRequestHint', {
            owned: teamLimit.owned,
            limit: teamLimit.limit,
          })
        "
      >
        <Input
          v-model="form.max_owned_teams"
          type="number"
          min="0"
          step="1"
          :disabled="hasPendingRequest"
        />
      </FormField>
    </template>
    <template v-else>
      <div
        v-if="plansError"
        role="alert"
        class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-xl border border-current/20 p-3 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p class="font-medium">{{ t('table.loadFailed') }}</p>
          <p class="text-xs opacity-90">{{ errorText(plansError) }}</p>
          <Button type="button" variant="outline" size="sm" @click="refetchPlans()">
            {{ t('common.retry') }}
          </Button>
        </div>
      </div>
      <div
        v-else-if="plansFetched && !plans?.length"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-3 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>{{ t('billing.noPlansAvailable') }}</p>
          <Button
            v-if="can('billing:manage')"
            variant="outline"
            size="sm"
            :as="RouterLink"
            :to="{ name: 'billing' }"
            @click="open = false"
          >
            <Package />{{ t('billing.managePlans') }}
          </Button>
        </div>
      </div>
      <template v-else>
        <FormField :label="t('billing.plan')" required>
          <OptionSelect
            v-model="form.plan_id"
            :disabled="hasPendingRequest"
            :placeholder="t('billing.pickPlan')"
            :options="(plans ?? []).map((p) => ({ value: p.id, label: p.name }))"
          />
        </FormField>
        <p v-if="chosen()" class="text-muted-foreground text-xs">
          {{ chosen()!.description }}<br />{{ quotaText(chosen()!.quota)
          }}<template v-if="chosen()!.max_owned_teams != null">
            · {{ teamLimitText(chosen()!.max_owned_teams) }}</template
          ><br />{{ policy(chosen()!.credit_policy) }}
          <template v-if="chosen()!.credit_schedules.length">
            <br />{{ schedulesSummary(chosen()!.credit_schedules) }}
          </template>
        </p>
      </template>
    </template>
    <FormField :label="t('billing.reason')">
      <Textarea
        v-model="form.reason"
        rows="3"
        required
        maxlength="2000"
        :disabled="hasPendingRequest"
      />
    </FormField>
  </FormDialog>
</template>
