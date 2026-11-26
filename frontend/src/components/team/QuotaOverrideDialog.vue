<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import ExpiryPicker from '@/components/billing/ExpiryPicker.vue'
import { expiryPayload, type ExpiryValue } from '@/components/billing/text'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ team: Schemas['TeamDetail'] }>()
const { t } = useI18n()
const { classes: tiers } = useAccelerators()

const form = reactive({
  hasQuota: true,
  quota: {} as ResourceValues,
  tierLimits: {} as Record<string, number | null>,
  hasMaxOwnedTeams: false,
  maxOwnedTeams: null as number | null,
  expiry: { expires_in: '7d' } as ExpiryValue,
  note: '',
})

watch(open, (now) => {
  if (!now) return
  const active = props.team.quota_override
  const baseQuota = active?.quota ?? props.team.baseline_quota
  Object.assign(form, {
    hasQuota: active ? !!active.quota : true,
    quota: { ...baseQuota },
    tierLimits: { ...baseQuota.accelerators },
    hasMaxOwnedTeams: active?.max_owned_teams != null,
    maxOwnedTeams: active?.max_owned_teams ?? props.team.team_limit?.limit ?? null,
    expiry: active?.expires_at ? { expires_at: active.expires_at } : { expires_in: '7d' },
    note: active?.note ?? '',
  })
})

const invalid = computed(
  () =>
    (!form.hasQuota && !(props.team.personal && form.hasMaxOwnedTeams)) ||
    (!form.expiry.expires_in && !form.expiry.expires_at),
)

const save = useAction(
  () => {
    const accelerators = Object.fromEntries(
      Object.entries(form.tierLimits).filter((entry): entry is [string, number] =>
        Number.isFinite(entry[1]),
      ),
    )
    const body: Schemas['QuotaOverrideIn'] = {
      ...(form.hasQuota && { quota: { ...form.quota, accelerators } as Schemas['Quota'] }),
      ...(props.team.personal &&
        form.hasMaxOwnedTeams &&
        typeof form.maxOwnedTeams === 'number' &&
        Number.isFinite(form.maxOwnedTeams) && { max_owned_teams: form.maxOwnedTeams }),
      note: form.note,
      ...expiryPayload(form.expiry),
    }
    return unwrap(
      api.PUT('/v1/teams/{team_id}/quota-override', {
        params: { path: { team_id: props.team.id } },
        body,
      }),
    )
  },
  {
    invalidate: ['teams'],
    success: () => t('team.quotaOverride.saved'),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="
      team.quota_override ? t('team.quotaOverride.editTitle') : t('team.quotaOverride.setTitle')
    "
    :description="t('team.quotaOverride.dialogHint')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    :disabled="invalid"
    @submit="save.mutate()"
  >
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('team.quotaOverride.overrideResources') }}</span>
      <Switch v-model="form.hasQuota" />
    </label>
    <template v-if="form.hasQuota">
      <ResourceFields
        v-model="form.quota"
        :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
      />
      <fieldset v-if="tiers.length" class="space-y-3">
        <legend class="text-muted-foreground text-xs font-medium">
          {{ t('team.tierLimits') }}
        </legend>
        <div class="grid grid-cols-2 gap-4">
          <FormField v-for="tier in tiers" :key="tier.name" :label="tier.title || tier.name">
            <Input
              v-model="form.tierLimits[tier.name]"
              type="number"
              min="0"
              step="1"
              :placeholder="t('team.unlimited')"
            />
          </FormField>
        </div>
      </fieldset>
    </template>

    <template v-if="team.personal && team.team_limit">
      <label class="flex items-center justify-between gap-4">
        <span class="text-[13px] font-medium">{{
          t('team.quotaOverride.overrideOwnedTeams')
        }}</span>
        <Switch v-model="form.hasMaxOwnedTeams" />
      </label>
      <FormField v-if="form.hasMaxOwnedTeams" :label="t('billing.maxOwnedTeams')">
        <Input v-model="form.maxOwnedTeams" type="number" min="0" step="1" required />
      </FormField>
    </template>

    <FormField :label="t('billing.validityLabel')" :hint="t('team.quotaOverride.expiryHint')">
      <ExpiryPicker v-model="form.expiry" required />
    </FormField>
    <FormField :label="t('team.note')" :hint="t('form.optional')">
      <Input v-model="form.note" maxlength="512" />
    </FormField>
  </FormDialog>
</template>
