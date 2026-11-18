<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { UsersRound } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import Badge from '@/components/ui/Badge.vue'
import DataTable from '@/components/ui/DataTable.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import Select from '@/components/ui/Select.vue'
import State from '@/components/ui/State.vue'
import { useFilter, usePaging } from '@/composables/urlState'
import { dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const router = useRouter()
const q = useFilter('q')
const kind = useFilter('kind')
const { page, pageSize, offset } = usePaging(50)

const { data, error, refetch } = useQuery({
  queryKey: ['teams', 'all', q, kind, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/teams', {
        params: {
          query: {
            all: true,
            q: q.value || undefined,
            kind: (kind.value || undefined) as 'personal' | 'shared' | undefined,
            limit: pageSize,
            offset: offset.value,
          },
        },
      }),
    ),
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'kind', label: t('team.kindLabel') },
  { key: 'members', label: t('team.members'), class: 'hidden sm:table-cell' },
  { key: 'created', label: t('common.created'), class: 'hidden md:table-cell' },
])
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(team) => team.id"
    :row-label="(team) => team.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!(q || kind)"
    clickable
    @open="(team) => router.push({ name: 'team', params: { id: team.id } })"
    @retry="refetch()"
    @reset="((q = ''), (kind = ''))"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('team.search')" />
      <div class="w-44">
        <Select
          v-model="kind"
          :aria-label="t('team.kindLabel')"
          :options="[
            { value: '', label: t('team.anyKind') },
            { value: 'shared', label: t('team.shared') },
            { value: 'personal', label: t('team.personalKind') },
          ]"
        />
      </div>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">{{ row.name }}</p>
      <p v-if="row.description" class="text-muted line-clamp-1">{{ row.description }}</p>
    </template>
    <template #cell-kind="{ row }">
      <Badge :tone="row.personal ? 'neutral' : 'brand'">
        {{ t(row.personal ? 'team.personalKind' : 'team.shared') }}
      </Badge>
    </template>
    <template #cell-members="{ row }">
      <span class="text-muted tabular-nums">{{ row.members }}</span>
    </template>
    <template #cell-created="{ row }">
      <span class="text-muted">{{ dateTime(row.created_at, locale) }}</span>
    </template>
    <template #empty>
      <State :icon="UsersRound" :title="t('team.emptyTitle')" />
    </template>
  </DataTable>
</template>
