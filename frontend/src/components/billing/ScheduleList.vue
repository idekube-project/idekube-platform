<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CalendarClock, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { credits, dateTime } from '@/lib/format'
import ScheduleDialog from './ScheduleDialog.vue'
import { useBillingText } from './text'

type Schedule = Schemas['CreditScheduleOut']
const { t, locale } = useI18n()
const { can } = useMe()
const { durationText, targetText } = useBillingText()

const page = ref(1)
const { data: schedules, error, refetch } = useQuery(apiQuery('/v1/billing/schedules'))

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'target', label: t('billing.schedule.target') },
  { key: 'grant', label: t('billing.schedule.grant') },
  { key: 'schedule', label: t('billing.schedule.cadence'), class: 'hidden md:table-cell' },
])

const editing = ref(false)
const edited = ref<Schedule>()
function edit(schedule?: Schedule) {
  edited.value = schedule
  editing.value = true
}

const remove = useAction(
  (schedule: Schedule) =>
    unwrap(
      api.DELETE('/v1/billing/schedules/{schedule_id}', {
        params: { path: { schedule_id: schedule.id } },
      }),
    ),
  { invalidate: ['billing'], success: () => t('billing.schedule.deleted') },
)

async function confirmRemove(schedule: Schedule) {
  if (
    await confirm({
      title: t('billing.schedule.deleteTitle', { name: schedule.name }),
      body: t('billing.schedule.deleteBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(schedule)
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="schedules"
    :row-key="(s) => s.id"
    :row-label="(s) => s.name"
    :total="schedules?.length ?? 0"
    :page-size="100"
    :error
    @retry="refetch()"
  >
    <template #toolbar>
      <p class="text-muted-foreground">{{ t('billing.schedule.hint') }}</p>
      <Button v-if="can('billing:credit')" class="ml-auto" @click="edit()">
        <Plus />{{ t('billing.schedule.new') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">
        {{ row.name }}
        <Badge :variant="row.enabled ? 'soft' : 'muted'" class="ml-1">
          {{ t(row.enabled ? 'billing.schedule.active' : 'billing.schedule.paused') }}
        </Badge>
      </p>
      <p v-if="row.description" class="text-muted-foreground text-xs">{{ row.description }}</p>
      <p v-if="row.last_error" class="text-destructive text-xs">{{ row.last_error }}</p>
    </template>
    <template #cell-target="{ row }">
      <RouterLink
        v-if="row.target_kind === 'team' && row.target_team_id"
        :to="`/teams/${row.target_team_id}?tab=credits`"
        class="hover:underline"
      >
        {{ targetText(row) }}
      </RouterLink>
      <span v-else>{{ targetText(row) }}</span>
    </template>
    <template #cell-grant="{ row }">
      <p class="font-medium tabular-nums">+{{ credits(row.credits, locale) }}</p>
      <p class="text-muted-foreground text-xs">{{ durationText(row.validity_spec) }}</p>
    </template>
    <template #cell-schedule="{ row }">
      <p class="text-xs">
        <code class="bg-muted rounded px-1 py-0.5 font-mono">{{ row.cron_expr }}</code>
        <span class="text-muted-foreground ml-1.5">{{ row.timezone }}</span>
      </p>
      <p v-if="row.next_run_at && row.enabled" class="text-muted-foreground text-xs">
        {{ t('billing.schedule.nextRun', { when: dateTime(row.next_run_at, locale) }) }}
      </p>
      <p v-if="row.last_run_at" class="text-muted-foreground text-xs">
        {{
          t('billing.schedule.lastRun', {
            when: dateTime(row.last_run_at, locale),
            n: row.last_granted_teams,
          })
        }}
      </p>
    </template>
    <template v-if="can('billing:credit')" #actions="{ row }">
      <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
      <IconButton :label="t('common.delete')" @click="confirmRemove(row)"><Trash2 /></IconButton>
    </template>
    <template #empty>
      <State
        :icon="CalendarClock"
        :title="t('billing.schedule.empty')"
        :body="t('billing.schedule.emptyBody')"
      />
    </template>
  </DataTable>
  <ScheduleDialog v-model:open="editing" :schedule="edited" />
</template>
