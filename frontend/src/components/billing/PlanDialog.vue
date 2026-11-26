<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { useSettingsText } from '@/components/settings/text'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { policySchema } from '@/lib/policy'

type Plan = Schemas['PlanOut']
const open = defineModel<boolean>('open', { required: true })
// The plan edited; none makes one.
const props = defineProps<{ plan?: Plan }>()
const { t } = useI18n()
const { data: meta } = useQuery(metaQuery)
const policyText = useSettingsText().fieldText(() => 'billing')

const blankQuota = (): ResourceValues => ({
  workspaces: 10,
  cpu_m: 8000,
  memory_mb: 16384,
  storage_mb: 51200,
  gpu: 0,
  bandwidth_mbps: 10000,
})
const form = reactive({
  name: '',
  description: '',
  default_for: '' as Plan['default_for'],
  max_owned_teams: null as number | null,
  hasQuota: false,
  quota: blankQuota(),
  hasPolicy: false,
  policy: { allowances: [], limits: [] } as Record<string, unknown>,
})
watch(open, (now) => {
  if (!now) return
  const p = props.plan
  Object.assign(form, {
    name: p?.name ?? '',
    description: p?.description ?? '',
    default_for: p?.default_for ?? '',
    max_owned_teams: p?.max_owned_teams ?? null,
    hasQuota: !!p?.quota,
    quota: p?.quota ? { ...p.quota } : blankQuota(),
    hasPolicy: !!p?.credit_policy,
    policy: structuredClone(p?.credit_policy ?? { allowances: [], limits: [] }),
  })
})
const body = computed<Schemas['PlanIn']>(() => ({
  name: form.name,
  description: form.description,
  default_for: form.default_for,
  max_owned_teams:
    form.default_for === 'shared'
      ? null
      : typeof form.max_owned_teams === 'number' && Number.isFinite(form.max_owned_teams)
        ? form.max_owned_teams
        : null,
  ...(form.hasQuota && { quota: { ...form.quota, accelerators: {} } as Schemas['Quota'] }),
  ...(form.hasPolicy && { credit_policy: form.policy as Schemas['Policy'] }),
}))
const save = useAction(
  () =>
    props.plan
      ? unwrap(
          api.PUT('/v1/plans/{plan_id}', {
            params: { path: { plan_id: props.plan.id } },
            body: body.value,
          }),
        )
      : unwrap(api.POST('/v1/plans', { body: body.value })),
  {
    invalidate: ['plans', 'teams'],
    success: () => t('billing.planSaved'),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="plan ? t('billing.editPlan', { name: plan.name }) : t('billing.newPlan')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <FormField :label="t('common.name')">
      <Input v-model="form.name" required maxlength="64" />
    </FormField>
    <FormField :label="t('common.description')" :hint="t('form.optional')">
      <Input v-model="form.description" maxlength="1024" />
    </FormField>
    <FormField :label="t('billing.defaultFor')" :hint="t('billing.defaultForHint')">
      <OptionSelect
        v-model="form.default_for"
        :options="[
          { value: '', label: t('billing.defaultNone') },
          { value: 'personal', label: t('billing.defaultPersonal') },
          { value: 'shared', label: t('billing.defaultShared') },
        ]"
      />
    </FormField>
    <FormField
      v-if="form.default_for !== 'shared'"
      :label="t('billing.maxOwnedTeams')"
      :hint="t('billing.maxTeamsHint')"
    >
      <Input
        v-model="form.max_owned_teams"
        type="number"
        min="0"
        step="1"
        :placeholder="t('billing.maxTeamsPlaceholder', { n: meta?.team.max_owned_teams ?? 3 })"
      />
    </FormField>
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('billing.setsQuota') }}</span>
      <Switch v-model="form.hasQuota" />
    </label>
    <ResourceFields
      v-if="form.hasQuota"
      v-model="form.quota"
      :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
    />
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('billing.setsPolicy') }}</span>
      <Switch v-model="form.hasPolicy" />
    </label>
    <SchemaForm
      v-if="form.hasPolicy"
      v-model="form.policy"
      :schema="policySchema"
      def="Policy"
      :text="policyText"
    />
  </FormDialog>
</template>
