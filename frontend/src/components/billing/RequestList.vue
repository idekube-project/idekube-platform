<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Check, Inbox, Undo2, X } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import DataTable from '@/components/common/DataTable.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { dateTime, relativeTime } from '@/lib/format'
import ExpiryPicker from './ExpiryPicker.vue'
import { emptyExpiry, expiryPayload, useBillingText, type ExpiryValue } from './text'

type Request = Schemas['RequestOut']
type Status = Request['status'] | ''
// The requests of a team, or of every team; those who decide decide here.
const props = defineProps<{ teamId?: string; mayWithdraw?: boolean }>()
const { t, locale } = useI18n()
const { me, can } = useMe()
const { asked } = useBillingText()

const status = ref<Status>(props.teamId ? '' : 'pending')
const page = ref(1)
const pageSize = 20
watch([status, () => props.teamId], () => {
  page.value = 1
})
const query = () => ({
  status: status.value,
  limit: pageSize,
  offset: (page.value - 1) * pageSize,
})
const { data, error, refetch } = props.teamId
  ? useQuery({
      ...apiQuery('/v1/teams/{team_id}/requests', () => ({
        params: { path: { team_id: props.teamId! }, query: query() },
      })),
      placeholderData: keepPreviousData,
    })
  : useQuery({
      ...apiQuery('/v1/requests', () => ({ params: { query: query() } })),
      placeholderData: keepPreviousData,
    })

const columns = computed(() => [
  ...(props.teamId ? [] : [{ key: 'team', label: t('billing.team') }]),
  { key: 'asked', label: t('billing.what') },
  { key: 'status', label: t('common.status') },
  { key: 'when', label: t('billing.when'), class: 'hidden md:table-cell' },
])
const tones = { pending: 'info', approved: 'soft', rejected: 'danger', withdrawn: 'muted' } as const

const deciding = reactive({
  open: false,
  request: null as Request | null,
  verdict: 'approve' as 'approve' | 'reject',
  expiry: emptyExpiry() as ExpiryValue,
  note: '',
})
const supportsExpiry = computed(() => deciding.verdict === 'approve')
const approveExpiryHint = computed(() => {
  switch (deciding.request?.kind) {
    case 'quota':
      return t('billing.quotaOverrideApproveHint')
    case 'plan':
      return t('billing.planOverrideApproveHint')
    default:
      return t('billing.validityApproveHint')
  }
})
const decide = useAction(
  () =>
    unwrap(
      deciding.verdict === 'approve'
        ? api.POST('/v1/requests/{request_id}/approve', {
            params: { path: { request_id: deciding.request!.id } },
            body: {
              note: deciding.note,
              ...(supportsExpiry.value ? expiryPayload(deciding.expiry) : {}),
            },
          })
        : api.POST('/v1/requests/{request_id}/reject', {
            params: { path: { request_id: deciding.request!.id } },
            body: { note: deciding.note },
          }),
    ),
  {
    invalidate: ['requests', 'teams', 'plans'],
    success: () => t(deciding.verdict === 'approve' ? 'billing.approved' : 'billing.rejected'),
    done: () => (deciding.open = false),
  },
)
const withdraw = useAction(
  (r: Request) =>
    unwrap(
      api.POST('/v1/requests/{request_id}/withdraw', { params: { path: { request_id: r.id } } }),
    ),
  { invalidate: ['requests', 'teams'], success: () => t('billing.withdrawn') },
)
function open(r: Request, verdict: 'approve' | 'reject') {
  Object.assign(deciding, {
    open: true,
    request: r,
    verdict,
    expiry: emptyExpiry(),
    note: '',
  })
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(r) => r.id"
    :row-label="(r) => asked(r)"
    :total="data?.total ?? 0"
    :page-size
    :error
    @retry="refetch()"
  >
    <template #toolbar>
      <Segmented
        v-model="status"
        :label="t('common.status')"
        :options="[
          { value: 'pending', label: t('billing.status.pending') },
          { value: '', label: t('billing.all') },
        ]"
      />
    </template>
    <template #cell-team="{ row }">
      <RouterLink
        :to="`/teams/${row.team_id}?tab=${row.kind === 'credits' ? 'credits' : 'quota'}`"
        class="font-medium hover:underline"
        >{{ row.team_name }}</RouterLink
      >
    </template>
    <template #cell-asked="{ row }">
      <p class="font-medium">{{ asked(row) }}</p>
      <p v-if="row.expires_at" class="text-muted-foreground text-xs">
        {{
          Date.parse(row.expires_at) <= Date.now()
            ? t('billing.expiredAt', { when: dateTime(row.expires_at, locale) })
            : t('billing.expiresAt', { when: dateTime(row.expires_at, locale) })
        }}
      </p>
      <p v-else-if="row.status === 'approved'" class="text-muted-foreground text-xs">
        {{ t('billing.validity.permanent') }}
      </p>
      <p class="text-muted-foreground line-clamp-2 text-xs whitespace-pre-line">{{ row.reason }}</p>
      <p v-if="row.note" class="text-muted-foreground text-xs">
        {{ t('billing.noteBy', { name: row.decided_by, note: row.note }) }}
      </p>
    </template>
    <template #cell-status="{ row }">
      <Badge :variant="tones[row.status]">{{ t(`billing.status.${row.status}`) }}</Badge>
    </template>
    <template #cell-when="{ row }">
      <span class="text-muted-foreground"
        >{{ relativeTime(row.created_at, locale) }} · {{ row.requested_by }}</span
      >
    </template>
    <template #actions="{ row }">
      <template v-if="row.status === 'pending'">
        <IconButton
          v-if="can('billing:manage')"
          :label="t('billing.approve')"
          @click="open(row, 'approve')"
          ><Check
        /></IconButton>
        <IconButton
          v-if="can('billing:manage')"
          :label="t('billing.reject')"
          @click="open(row, 'reject')"
          ><X
        /></IconButton>
        <IconButton
          v-if="mayWithdraw || row.requested_by_id === me?.id"
          :label="t('billing.withdraw')"
          @click="withdraw.mutate(row)"
          ><Undo2
        /></IconButton>
      </template>
    </template>
    <template #empty>
      <State :icon="Inbox" :title="t('billing.noRequests')" />
    </template>
  </DataTable>

  <FormDialog
    v-model:open="deciding.open"
    :title="t(deciding.verdict === 'approve' ? 'billing.approveTitle' : 'billing.rejectTitle')"
    :action="t(deciding.verdict === 'approve' ? 'billing.approve' : 'billing.reject')"
    :loading="decide.isPending.value"
    @submit="decide.mutate()"
  >
    <p v-if="deciding.request" class="text-muted-foreground">
      {{ deciding.request.team_name }} · {{ asked(deciding.request) }}
    </p>
    <FormField v-if="supportsExpiry" :label="t('billing.validityLabel')" :hint="approveExpiryHint">
      <ExpiryPicker v-model="deciding.expiry" />
    </FormField>
    <FormField :label="t('billing.note')" :hint="t('billing.noteHint')">
      <Textarea v-model="deciding.note" rows="3" maxlength="2000" />
    </FormField>
  </FormDialog>
</template>
