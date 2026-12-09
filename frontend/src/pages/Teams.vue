<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Mail, Plus, Trash2, UsersRound } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import DataTable from '@/components/common/DataTable.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { reportBatch, useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useFilter, usePaging } from '@/composables/urlState'
import { dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const router = useRouter()
const { can } = useMe()
const q = useFilter('q')
const kind = useFilter('kind')
const scopeParam = useFilter('scope')
const { page, pageSize, offset } = usePaging(50)

const canReadAll = computed(() =>
  can(['team:read', 'billing:read', 'billing:manage', 'billing:credit', 'billing:quota']),
)
const scope = computed({
  get: () => (canReadAll.value ? scopeParam.value || 'all' : 'mine'),
  set: (value: string) => {
    scopeParam.value = value
  },
})

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/teams', () => ({
    params: {
      query: {
        all: canReadAll.value && scope.value === 'all' ? true : undefined,
        q: q.value || undefined,
        kind: (kind.value || undefined) as 'personal' | 'shared' | undefined,
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  placeholderData: keepPreviousData,
})

const { data: invitations } = useQuery(apiQuery('/v1/invitations'))
const pendingInvitations = computed(() => invitations.value?.length ?? 0)

// Shared teams deleted many at once, each as alone; those it could not
// delete stay selected.
const selected = ref<string[]>([])
watch([scope, kind, q], () => {
  selected.value = []
})
const nameOf = (id: string) => data.value?.items.find((team) => team.id === id)?.name ?? id
const batch = useAction(
  async () => {
    const result = await unwrap(
      api.POST('/v1/teams/batch', { body: { ids: selected.value, action: 'delete' } }),
    )
    reportBatch(result, 'team.delete', nameOf)
    selected.value = Object.keys(result.failed)
  },
  { invalidate: ['teams', 'workspaces', 'volumes'] },
)
async function batchDelete() {
  const confirmed = await confirm({
    title: t('team.deleteManyTitle', selected.value.length),
    body: `${selected.value.map(nameOf).join(', ')}\n\n${t('team.deleteBody')}`,
    action: t('common.delete'),
  })
  if (confirmed) batch.mutate()
}

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'kind', label: t('team.kindLabel') },
  { key: 'role', label: t('team.roleLabel'), class: 'hidden sm:table-cell' },
  { key: 'members', label: t('team.members'), class: 'hidden sm:table-cell' },
  { key: 'created', label: t('common.created'), class: 'hidden md:table-cell' },
])
</script>

<template>
  <DataTable
    v-model:page="page"
    v-model:selected="selected"
    :columns
    :rows="data?.items"
    :row-key="(team) => team.id"
    :row-label="(team) => team.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!(q || kind)"
    selectable
    :can-select="(team) => !team.personal && (team.my_role === 'owner' || can('team:manage'))"
    clickable
    @open="(team) => router.push({ name: 'team', params: { id: team.id } })"
    @retry="refetch()"
    @reset="((q = ''), (kind = ''))"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('team.search')" />
      <div class="w-44">
        <OptionSelect
          v-model="kind"
          :aria-label="t('team.kindLabel')"
          :options="[
            { value: '', label: t('team.anyKind') },
            { value: 'shared', label: t('team.shared') },
            { value: 'personal', label: t('team.personalKind') },
          ]"
        />
      </div>
      <Segmented
        v-if="canReadAll"
        v-model="scope"
        :label="t('team.scope')"
        :options="[
          { value: 'mine', label: t('team.mine') },
          { value: 'all', label: t('team.all') },
        ]"
      />
      <div class="ml-auto flex items-center gap-2">
        <Button
          v-if="pendingInvitations > 0"
          variant="outline"
          :as="RouterLink"
          :to="{ name: 'invitations' }"
        >
          <Mail />{{ t('team.pendingInvitations', pendingInvitations) }}
        </Button>
        <Button v-if="can('team:create')" :as="RouterLink" :to="{ name: 'team-new' }">
          <Plus />{{ t('team.create') }}
        </Button>
      </div>
    </template>
    <template #selection>
      <Button variant="outline" size="sm" :disabled="batch.isPending.value" @click="batchDelete">
        <Trash2 />{{ t('common.delete') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="font-medium">{{ row.name }}</p>
      <p v-if="row.description" class="text-muted-foreground line-clamp-1">{{ row.description }}</p>
    </template>
    <template #cell-kind="{ row }">
      <Badge :variant="row.personal ? 'muted' : 'soft'">
        {{ t(row.personal ? 'team.personalKind' : 'team.shared') }}
      </Badge>
    </template>
    <template #cell-role="{ row }">
      <Badge v-if="row.my_role" :variant="row.my_role === 'owner' ? 'soft' : 'muted'">
        {{ t(`team.role.${row.my_role}`) }}
      </Badge>
      <span v-else class="text-muted-foreground">—</span>
    </template>
    <template #cell-members="{ row }">
      <span class="text-muted-foreground tabular-nums">{{ row.members }}</span>
    </template>
    <template #cell-created="{ row }">
      <span class="text-muted-foreground">{{ dateTime(row.created_at, locale) }}</span>
    </template>
    <template #empty>
      <State :icon="UsersRound" :title="t('team.emptyTitle')">
        <Button v-if="can('team:create')" :as="RouterLink" :to="{ name: 'team-new' }">
          <Plus />{{ t('team.create') }}
        </Button>
      </State>
    </template>
  </DataTable>
</template>
