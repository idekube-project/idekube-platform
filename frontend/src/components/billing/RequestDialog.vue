<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { useBillingText, type CreditValidity } from './text'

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
const { quota: quotaText, teamLimit: teamLimitText, policy, validityOptions } = useBillingText()

const { data: plans } = useQuery({ ...apiQuery('/v1/plans'), enabled: open })
const form = reactive({
  kind: 'credits' as Kind,
  plan_id: '',
  quota: {} as ResourceValues,
  max_owned_teams: null as number | null,
  credits: null as number | null,
  validity: 'permanent' as CreditValidity,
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
      validity: 'permanent',
      reason: '',
    })
})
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
          reason: form.reason,
          ...(form.kind === 'plan' && { plan_id: form.plan_id }),
          ...(form.kind === 'credits' && { credits: form.credits ?? 0, validity: form.validity }),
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
    @submit="ask.mutate()"
  >
    <FormField :label="t('billing.what')">
      <OptionSelect
        v-model="form.kind"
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
        <Input v-model="form.credits" type="number" min="1" step="any" required />
      </FormField>
      <FormField :label="t('billing.validityLabel')" :hint="t('billing.validityRequestHint')">
        <OptionSelect v-model="form.validity" :options="validityOptions" />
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
        <Input v-model="form.max_owned_teams" type="number" min="0" step="1" />
      </FormField>
    </template>
    <template v-else>
      <FormField :label="t('billing.plan')">
        <OptionSelect
          v-model="form.plan_id"
          :placeholder="t('billing.pickPlan')"
          :options="(plans ?? []).map((p) => ({ value: p.id, label: p.name }))"
        />
      </FormField>
      <p v-if="chosen()" class="text-muted-foreground text-xs">
        {{ chosen()!.description }}<br />{{ quotaText(chosen()!.quota)
        }}<template v-if="chosen()!.max_owned_teams != null">
          · {{ teamLimitText(chosen()!.max_owned_teams) }}</template
        ><br />{{ policy(chosen()!.credit_policy) }}
      </p>
    </template>
    <FormField :label="t('billing.reason')">
      <Textarea v-model="form.reason" rows="3" required maxlength="2000" />
    </FormField>
  </FormDialog>
</template>
