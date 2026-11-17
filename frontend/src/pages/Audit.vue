<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { ScrollText } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import DataTable from '@/components/ui/DataTable.vue'
import Input from '@/components/ui/Input.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import Select from '@/components/ui/Select.vue'
import State from '@/components/ui/State.vue'
import { useFilter, usePaging } from '@/composables/urlState'
import { AUDIT_ACTIONS } from '@/lib/audit'
import { dateTime } from '@/lib/format'

const { t, te, locale } = useI18n()
const q = useFilter('q')
const action = useFilter('action')
const since = useFilter('since')
const until = useFilter('until')
const { page, pageSize, offset } = usePaging(50)

const startOfDay = (day: string) => new Date(`${day}T00:00:00`)
const endOfDay = (day: string) => new Date(startOfDay(day).getTime() + 86_400_000)

const { data, error, refetch } = useQuery({
  queryKey: ['audit', q, action, since, until, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/audit', {
        params: {
          query: {
            q: q.value || undefined,
            action: action.value || undefined,
            since: since.value ? startOfDay(since.value).toISOString() : undefined,
            until: until.value ? endOfDay(until.value).toISOString() : undefined,
            limit: pageSize,
            offset: offset.value,
          },
        },
      }),
    ),
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'at', label: t('audit.time') },
  { key: 'actor', label: t('audit.actor') },
  { key: 'action', label: t('audit.action') },
  { key: 'detail', label: t('audit.detail'), class: 'hidden md:table-cell' },
  { key: 'ip', label: t('audit.ip'), class: 'hidden lg:table-cell' },
])
const actionLabel = (value: string) =>
  te(`audit.actions.${value}`) ? t(`audit.actions.${value}`) : value
const detail = (value: Record<string, unknown>) =>
  Object.entries(value)
    .filter(([, item]) => item !== '' && item !== null)
    .map(([key, item]) => `${key}: ${Array.isArray(item) ? item.join(', ') : String(item)}`)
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
        <Select
          v-model="action"
          :aria-label="t('audit.action')"
          :options="[
            { value: '', label: t('audit.anyAction') },
            ...AUDIT_ACTIONS.map((value) => ({ value, label: actionLabel(value) })),
          ]"
        />
      </div>
      <label class="text-muted flex items-center gap-2 text-xs">
        {{ t('audit.since') }}
        <Input v-model="since" type="date" class="w-38" :max="until || undefined" />
      </label>
      <label class="text-muted flex items-center gap-2 text-xs">
        {{ t('audit.until') }}
        <Input v-model="until" type="date" class="w-38" :min="since || undefined" />
      </label>
    </template>
    <template #cell-at="{ row }">
      <time :datetime="row.at" class="text-muted whitespace-nowrap tabular-nums">
        {{ dateTime(row.at, locale) }}
      </time>
    </template>
    <template #cell-actor="{ row }">{{ row.actor_name || t('audit.system') }}</template>
    <template #cell-action="{ row }">
      <p class="font-medium">{{ actionLabel(row.action) }}</p>
      <p class="text-muted font-mono text-xs break-all md:hidden">{{ detail(row.detail) }}</p>
    </template>
    <template #cell-detail="{ row }">
      <span class="text-muted font-mono text-xs break-all">{{
        detail(row.detail) || row.target
      }}</span>
    </template>
    <template #cell-ip="{ row }">
      <span class="text-muted font-mono text-xs">{{ row.ip }}</span>
    </template>
    <template #empty>
      <State :icon="ScrollText" :title="t('audit.emptyTitle')" />
    </template>
  </DataTable>
</template>
