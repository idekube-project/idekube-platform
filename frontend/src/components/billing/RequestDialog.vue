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
import { useBillingText } from './text'

type Kind = Schemas['RequestIn']['kind']
const open = defineModel<boolean>('open', { required: true })
// The team asking, with what it has now to start from.
const props = defineProps<{ teamId: string; quota: Schemas['Quota'] }>()
const { t } = useI18n()
const { quota: quotaText, policy } = useBillingText()

const { data: plans } = useQuery({ ...apiQuery('/v1/plans'), enabled: open })
const form = reactive({
  kind: 'credits' as Kind,
  plan_id: '',
  quota: {} as ResourceValues,
  credits: null as number | null,
  reason: '',
})
watch(open, (now) => {
  if (now)
    Object.assign(form, {
      kind: 'credits',
      plan_id: '',
      quota: { ...props.quota },
      credits: null,
      reason: '',
    })
})
const ask = useAction(
  () =>
    unwrap(
      api.POST('/v1/teams/{team_id}/requests', {
        params: { path: { team_id: props.teamId } },
        body: {
          kind: form.kind,
          reason: form.reason,
          ...(form.kind === 'plan' && { plan_id: form.plan_id }),
          ...(form.kind === 'credits' && { credits: form.credits ?? 0 }),
          ...(form.kind === 'quota' && {
            quota: { ...form.quota, accelerators: props.quota.accelerators } as Schemas['Quota'],
          }),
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
    <FormField v-if="form.kind === 'credits'" :label="t('billing.credits')">
      <Input v-model="form.credits" type="number" min="1" step="any" required />
    </FormField>
    <ResourceFields
      v-else-if="form.kind === 'quota'"
      v-model="form.quota"
      :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
    />
    <template v-else>
      <FormField :label="t('billing.plan')">
        <OptionSelect
          v-model="form.plan_id"
          :placeholder="t('billing.pickPlan')"
          :options="(plans ?? []).map((p) => ({ value: p.id, label: p.name }))"
        />
      </FormField>
      <p v-if="chosen()" class="text-muted-foreground text-xs">
        {{ chosen()!.description }}<br />{{ quotaText(chosen()!.quota) }}<br />{{
          policy(chosen()!.credit_policy)
        }}
      </p>
    </template>
    <FormField :label="t('billing.reason')">
      <Textarea v-model="form.reason" rows="3" required maxlength="2000" />
    </FormField>
  </FormDialog>
</template>
