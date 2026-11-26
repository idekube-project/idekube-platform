<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { HandCoins } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import RequestDialog from '@/components/billing/RequestDialog.vue'
import RequestList from '@/components/billing/RequestList.vue'
import { useBillingText } from '@/components/billing/text'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'

// A team's plan, what it asked for, and how to ask for more.
const props = defineProps<{ team: Schemas['TeamDetail']; admin: boolean }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const { quota, teamLimit, policy } = useBillingText()
const asking = ref(false)
const askKind = ref<Schemas['RequestIn']['kind']>('credits')

watch(
  () => route.query.ask,
  (val) => {
    if (!props.admin) return
    if (val === 'credits' || val === 'quota' || val === 'plan') {
      askKind.value = val
      asking.value = true
      const query = { ...route.query }
      delete query.ask
      router.replace({ query })
    }
  },
  { immediate: true },
)
function openAsk() {
  askKind.value = 'credits'
  asking.value = true
}

const { data: plans } = useQuery({ ...apiQuery('/v1/plans'), enabled: () => can('billing:manage') })
const plan = computed(() => props.team.plan)
const given = computed({
  get: () => (plan.value && !plan.value.default ? plan.value.id : ''),
  set: (id) => assign.mutate(id || null),
})
const assign = useAction(
  (id: string | null) =>
    unwrap(
      api.PUT('/v1/teams/{team_id}/plan', {
        params: { path: { team_id: props.team.id } },
        body: { plan_id: id },
      }),
    ),
  { invalidate: ['teams'], success: () => t('billing.planGiven') },
)
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-start gap-3">
      <div class="min-w-0 flex-1">
        <h3 class="font-semibold">
          {{ plan ? t('billing.planIs', { name: plan.name }) : t('billing.noPlan') }}
          <span v-if="plan?.default" class="text-muted-foreground text-xs font-normal">
            · {{ t('billing.byDefault') }}</span
          >
        </h3>
        <p class="text-muted-foreground text-xs">
          {{ quota(team.usage.quota)
          }}<template v-if="team.team_limit"> · {{ teamLimit(team.team_limit.limit) }}</template> ·
          {{ policy(team.credit.policy) }}
        </p>
      </div>
      <OptionSelect
        v-if="can('billing:manage')"
        v-model="given"
        class="w-48"
        :aria-label="t('billing.givePlan')"
        :options="[
          { value: '', label: t('billing.defaultOfKind') },
          ...(plans ?? []).map((p) => ({ value: p.id, label: p.name })),
        ]"
      />
      <Button v-if="admin" variant="outline" @click="openAsk">
        <HandCoins />{{ t('billing.ask') }}
      </Button>
    </header>
    <RequestList :team-id="team.id" :may-withdraw="admin" />
  </section>
  <RequestDialog
    v-model:open="asking"
    :team-id="team.id"
    :quota="team.usage.quota"
    :team-limit="team.team_limit"
    :initial-kind="askKind"
  />
</template>
