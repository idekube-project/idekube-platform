<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CalendarClock, HandCoins, Package } from 'lucide-vue-next'
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import ExpiryPicker from '@/components/billing/ExpiryPicker.vue'
import RequestList from '@/components/billing/RequestList.vue'
import {
  emptyExpiry,
  expiryPayload,
  useBillingText,
  type ExpiryValue,
} from '@/components/billing/text'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { credits, dateTime } from '@/lib/format'

// A team's effective plan (permanent or temporary), recurring plan grants, what it asked for, and how to ask for more.
const props = defineProps<{ team: Schemas['TeamDetail']; admin: boolean }>()
const emit = defineEmits<{ ask: [kind: Schemas['RequestIn']['kind']] }>()
const { t, locale } = useI18n()
const { can } = useMe()
const { quota, teamLimit, policy, durationText } = useBillingText()

const { data: plans, isFetched: plansFetched } = useQuery({
  ...apiQuery('/v1/plans'),
  enabled: () => can('billing:manage'),
})
const plan = computed(() => props.team.plan)
const baselinePlan = computed(() => props.team.baseline_plan)
const planOverride = computed(() => props.team.plan_override)

const assigning = reactive({
  open: false,
  plan_id: '',
  expiry: emptyExpiry() as ExpiryValue,
  note: '',
})
const isTemporary = computed(
  () => !!assigning.plan_id && !!(assigning.expiry.expires_in || assigning.expiry.expires_at),
)

function openAssign() {
  const ov = planOverride.value
  const base = baselinePlan.value
  Object.assign(assigning, {
    open: true,
    plan_id: ov ? ov.plan_id : base && !base.default ? base.id : '',
    expiry: ov ? { expires_at: ov.expires_at } : emptyExpiry(),
    note: ov?.note ?? '',
  })
}

const assign = useAction(
  () =>
    unwrap(
      api.PUT('/v1/teams/{team_id}/plan', {
        params: { path: { team_id: props.team.id } },
        body: {
          plan_id: assigning.plan_id || null,
          ...(isTemporary.value
            ? { note: assigning.note, ...expiryPayload(assigning.expiry) }
            : {}),
        },
      }),
    ),
  {
    invalidate: ['teams', 'plans'],
    success: () => t(isTemporary.value ? 'billing.planOverride.saved' : 'billing.planGiven'),
    done: () => (assigning.open = false),
  },
)

const revokeOverride = useAction(
  () =>
    unwrap(
      api.DELETE('/v1/teams/{team_id}/plan-override', {
        params: { path: { team_id: props.team.id } },
      }),
    ),
  {
    invalidate: ['teams', 'plans'],
    success: () => t('billing.planOverride.revoked'),
  },
)

async function confirmRevoke() {
  if (
    await confirm({
      title: t('billing.planOverride.revokeTitle'),
      body: t('billing.planOverride.revokeBody'),
      action: t('billing.planOverride.revoke'),
    })
  ) {
    revokeOverride.mutate()
  }
}
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-start gap-3">
      <div class="min-w-0 flex-1 space-y-1">
        <h3 class="flex flex-wrap items-center gap-2 font-semibold">
          <span>{{ plan ? t('billing.planIs', { name: plan.name }) : t('billing.noPlan') }}</span>
          <Badge v-if="planOverride" variant="warning">
            {{
              t('billing.planOverride.activeBadge', {
                when: dateTime(planOverride.expires_at, locale),
              })
            }}
          </Badge>
          <span v-else-if="plan?.default" class="text-muted-foreground text-xs font-normal">
            · {{ t('billing.byDefault') }}
          </span>
        </h3>
        <p v-if="planOverride" class="text-muted-foreground text-xs">
          {{
            t('billing.planOverride.revertsTo', {
              baseline: baselinePlan ? baselinePlan.name : t('billing.platformDefault'),
            })
          }}
          <template v-if="planOverride.note"> · {{ planOverride.note }}</template>
          <template v-if="planOverride.created_by_name">
            · {{ planOverride.created_by_name }}</template
          >
        </p>
        <p class="text-muted-foreground text-xs">
          {{ quota(team.usage.quota)
          }}<template v-if="team.team_limit"> · {{ teamLimit(team.team_limit.limit) }}</template> ·
          {{ policy(team.credit.policy) }}
        </p>
        <ul
          v-if="team.plan_schedules.length"
          class="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 pt-1 text-xs"
        >
          <li
            v-for="sched in team.plan_schedules"
            :key="sched.id"
            class="inline-flex items-center gap-1.5"
          >
            <CalendarClock class="size-3.5 shrink-0" aria-hidden="true" />
            <span class="text-foreground font-medium">+{{ credits(sched.credits, locale) }}</span>
            <span>{{ sched.name }}</span>
            <code class="bg-muted rounded px-1 py-0.5 font-mono text-[11px]">{{
              sched.cron_expr
            }}</code>
            <span>{{ sched.timezone }}</span>
            <template v-if="sched.validity_spec">
              · {{ durationText(sched.validity_spec) }}
            </template>
          </li>
        </ul>
      </div>
      <div class="flex flex-wrap gap-2">
        <Button v-if="can('billing:manage')" variant="outline" @click="openAssign">
          <Package />{{ t('billing.givePlan') }}
        </Button>
        <Button
          v-if="can('billing:manage') && planOverride"
          variant="outline"
          :loading="revokeOverride.isPending.value"
          @click="confirmRevoke"
        >
          {{ t('billing.planOverride.revoke') }}
        </Button>
        <Button v-if="admin" variant="outline" @click="emit('ask', 'credits')">
          <HandCoins />{{ t('billing.ask') }}
        </Button>
      </div>
    </header>
    <RequestList :team-id="team.id" :may-withdraw="admin" />
  </section>

  <FormDialog
    v-if="can('billing:manage')"
    v-model:open="assigning.open"
    :title="t('billing.givePlan')"
    :description="t('billing.planOverride.dialogHint')"
    :action="t('common.save')"
    :loading="assign.isPending.value"
    @submit="assign.mutate()"
  >
    <FormField :label="t('billing.plan')">
      <OptionSelect
        v-model="assigning.plan_id"
        :aria-label="t('billing.givePlan')"
        :options="[
          { value: '', label: t('billing.defaultOfKind') },
          ...(plans ?? []).map((p) => ({ value: p.id, label: p.name })),
        ]"
      />
    </FormField>
    <p v-if="plansFetched && !plans?.length" class="text-muted-foreground text-xs">
      {{ t('billing.noPlansAvailable') }}
      <RouterLink
        :to="{ name: 'billing' }"
        class="text-primary font-medium hover:underline"
        @click="assigning.open = false"
      >
        {{ t('billing.managePlans') }}
      </RouterLink>
    </p>
    <FormField
      v-if="assigning.plan_id"
      :label="t('billing.validityLabel')"
      :hint="t('billing.planOverride.expiryHint')"
    >
      <ExpiryPicker v-model="assigning.expiry" />
    </FormField>
    <FormField v-if="isTemporary" :label="t('team.note')" :hint="t('form.optional')">
      <Input v-model="assigning.note" maxlength="512" />
    </FormField>
  </FormDialog>
</template>
