<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Download, ScrollText } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import { Input } from '@/components/ui/input'
import SearchInput from '@/components/common/SearchInput.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { toast } from '@/composables/toast'
import { useFilter, usePaging } from '@/composables/urlState'
import { auditActionValues } from '@/api/schema'
import { dateTime } from '@/lib/format'

const { t, te, locale } = useI18n()
const q = useFilter('q')
const action = useFilter('action')
const since = useFilter('since')
const until = useFilter('until')
const { page, pageSize, offset } = usePaging(50)

const startOfDay = (day: string) => new Date(`${day}T00:00:00`)
const endOfDay = (day: string) => new Date(startOfDay(day).getTime() + 86_400_000)

const filters = () => ({
  q: q.value || undefined,
  action: action.value || undefined,
  since: since.value ? startOfDay(since.value).toISOString() : undefined,
  until: until.value ? endOfDay(until.value).toISOString() : undefined,
})
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/audit', () => ({
    params: { query: { ...filters(), limit: pageSize, offset: offset.value } },
  })),
  placeholderData: keepPreviousData,
})

// Every record the filters select, as JSON Lines, to keep beyond the retention.
const exporting = useAction(
  async () => {
    const records = (await unwrap(
      api.GET('/v1/audit/export', { params: { query: filters() }, parseAs: 'blob' }),
    )) as Blob
    if (!records.size) {
      toast.success(t('audit.exportEmpty'))
      return
    }
    const link = document.createElement('a')
    link.href = URL.createObjectURL(records)
    link.download = `audit-${new Date().toISOString().slice(0, 10)}.jsonl`
    link.click()
    URL.revokeObjectURL(link.href)
    toast.success(t('audit.exported'))
  },
  { invalidate: [] },
)

const columns = computed(() => [
  { key: 'at', label: t('audit.time') },
  { key: 'actor', label: t('audit.actor') },
  { key: 'action', label: t('audit.action') },
  { key: 'detail', label: t('audit.detail'), class: 'hidden md:table-cell' },
  { key: 'ip', label: t('audit.ip'), class: 'hidden lg:table-cell' },
])
// A module's actions are labelled among its own messages.
function actionLabel(value: string) {
  const [resource, verb] = value.split('.')
  const key = [`audit.actions.${value}`, `modules.${resource}.audit.${verb}`].find((k) => te(k))
  return key ? t(key) : value
}
function formatDetailValue(item: unknown): string {
  if (Array.isArray(item)) return item.map(formatDetailValue).join(', ')
  if (item !== null && typeof item === 'object') return JSON.stringify(item)
  return String(item)
}
const detail = (value: Record<string, unknown>) =>
  Object.entries(value)
    .filter(([, item]) => item !== '' && item !== null && item !== undefined)
    .map(([key, item]) => `${key}: ${formatDetailValue(item)}`)
    .join(' · ')

function resetFilters() {
  q.value = ''
  action.value = ''
  since.value = ''
  until.value = ''
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(entry) => String(entry.id)"
    :row-label="(entry) => entry.action"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!(q || action || since || until)"
    @retry="refetch()"
    @reset="resetFilters"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('audit.search')" />
      <div class="w-52">
        <OptionSelect
          v-model="action"
          :aria-label="t('audit.action')"
          :options="[
            { value: '', label: t('audit.anyAction') },
            ...auditActionValues.map((value) => ({ value, label: actionLabel(value) })),
          ]"
        />
      </div>
      <label class="text-muted-foreground flex items-center gap-2 text-xs">
        {{ t('audit.since') }}
        <Input v-model="since" type="date" class="w-38" :max="until || undefined" />
      </label>
      <label class="text-muted-foreground flex items-center gap-2 text-xs">
        {{ t('audit.until') }}
        <Input v-model="until" type="date" class="w-38" :min="since || undefined" />
      </label>
      <Button
        variant="outline"
        class="ml-auto"
        :loading="exporting.isPending.value"
        @click="exporting.mutate()"
      >
        <Download />{{ t('audit.export') }}
      </Button>
    </template>
    <template #cell-at="{ row }">
      <time :datetime="row.at" class="text-muted-foreground whitespace-nowrap tabular-nums">
        {{ dateTime(row.at, locale) }}
      </time>
    </template>
    <template #cell-actor="{ row }">
      <template v-if="row.impersonator_name">
        {{ t('audit.actingFor', { by: row.impersonator_name, actor: row.actor_name }) }}
      </template>
      <template v-else>{{ row.actor_name || t('audit.system') }}</template>
    </template>
    <template #cell-action="{ row }">
      <p class="font-medium">{{ actionLabel(row.action) }}</p>
      <p class="text-muted-foreground font-mono text-xs break-all md:hidden">
        {{ detail(row.detail) }}
      </p>
    </template>
    <template #cell-detail="{ row }">
      <span class="text-muted-foreground font-mono text-xs break-all">{{
        detail(row.detail) || row.target
      }}</span>
    </template>
    <template #cell-ip="{ row }">
      <span class="text-muted-foreground font-mono text-xs">{{ row.ip }}</span>
    </template>
    <template #empty>
      <State :icon="ScrollText" :title="t('audit.emptyTitle')" />
    </template>
  </DataTable>
</template>
