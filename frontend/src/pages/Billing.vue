<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Package, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PlanDialog from '@/components/billing/PlanDialog.vue'
import RequestList from '@/components/billing/RequestList.vue'
import ScheduleList from '@/components/billing/ScheduleList.vue'
import { useBillingText } from '@/components/billing/text'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import State from '@/components/common/State.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useQueryParam } from '@/composables/urlState'

type Plan = Schemas['PlanOut']
const { t } = useI18n()
const { can } = useMe()
const { quota, teamLimit, policy } = useBillingText()
const canViewSchedules = computed(() => can(['billing:read', 'billing:credit', 'billing:manage']))
const canViewRequests = computed(() => can(['billing:read', 'billing:manage']))
const tabs = computed(() => [
  { value: 'plans', label: t('billing.plans') },
  ...(canViewSchedules.value ? [{ value: 'schedules', label: t('billing.schedules') }] : []),
  ...(canViewRequests.value ? [{ value: 'requests', label: t('billing.requests') }] : []),
])
const tab = useQueryParam('tab')
const active = computed({
  get: () => {
    const requested = tab.value
    if (requested && tabs.value.some((item) => item.value === requested)) return requested
    return tabs.value[0]?.value ?? 'plans'
  },
  set: (v) => (tab.value = v),
})

const page = ref(1)
const { data: plans, error, refetch } = useQuery({ ...apiQuery('/v1/plans') })
const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'gives', label: t('billing.gives'), class: 'hidden md:table-cell' },
  { key: 'teams', label: t('billing.teams'), class: 'hidden sm:table-cell' },
])
const editing = ref(false)
const edited = ref<Plan>()
function edit(plan?: Plan) {
  edited.value = plan
  editing.value = true
}
const remove = useAction(
  (plan: Plan) =>
    unwrap(api.DELETE('/v1/plans/{plan_id}', { params: { path: { plan_id: plan.id } } })),
  { invalidate: ['plans'], success: () => t('billing.planDeleted') },
)
async function confirmRemove(plan: Plan) {
  if (
    await confirm({
      title: t('billing.deletePlan', { name: plan.name }),
      body: t('billing.deletePlanBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(plan)
}
</script>

<template>
  <TabPanels v-model="active" :label="t('nav.billing')" :tabs>
    <template #plans>
      <DataTable
        v-model:page="page"
        :columns
        :rows="plans"
        :row-key="(p) => p.id"
        :row-label="(p) => p.name"
        :total="plans?.length ?? 0"
        :page-size="100"
        :error
        @retry="refetch()"
      >
        <template #toolbar>
          <p class="text-muted-foreground">{{ t('billing.plansHint') }}</p>
          <Button v-if="can('billing:manage')" class="ml-auto" @click="edit()">
            <Plus />{{ t('billing.newPlan') }}
          </Button>
        </template>
        <template #cell-name="{ row }">
          <p class="font-medium">
            {{ row.name }}
            <Badge v-if="row.default_for" variant="soft" class="ml-1">{{
              t(`billing.defaultBadge.${row.default_for}`)
            }}</Badge>
          </p>
          <p class="text-muted-foreground text-xs">{{ row.description }}</p>
        </template>
        <template #cell-gives="{ row }">
          <p>
            {{ quota(row.quota)
            }}<template v-if="row.max_owned_teams != null">
              · {{ teamLimit(row.max_owned_teams) }}</template
            >
          </p>
          <p class="text-muted-foreground text-xs">{{ policy(row.credit_policy) }}</p>
        </template>
        <template #cell-teams="{ row }">{{ row.teams }}</template>
        <template v-if="can('billing:manage')" #actions="{ row }">
          <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
          <IconButton :label="t('common.delete')" @click="confirmRemove(row)"
            ><Trash2
          /></IconButton>
        </template>
        <template #empty>
          <State :icon="Package" :title="t('billing.noPlans')" :body="t('billing.noPlansBody')" />
        </template>
      </DataTable>
      <PlanDialog v-model:open="editing" :plan="edited" />
    </template>
    <template v-if="canViewSchedules" #schedules>
      <ScheduleList />
    </template>
    <template v-if="canViewRequests" #requests>
      <RequestList />
    </template>
  </TabPanels>
</template>
