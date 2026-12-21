<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Boxes, CircleStop, Pencil, Play, Plus, Trash2 } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useTeam, useWorkspaceAccess } from '@/composables/team'
import { useFilter, usePaging } from '@/composables/urlState'
import { TRANSITIONAL } from '@/lib/phase'
import ClusterDetail from './ClusterDetail.vue'

type Cluster = Schemas['ClusterOut']
const { t } = useI18n()
const router = useRouter()
const { page, pageSize, offset } = usePaging()
const { current, everyone } = useTeam()
const { canAccess, canMaintain } = useWorkspaceAccess()
const selected = useFilter('c')
const teamId = computed(() => (everyone.value ? undefined : current.value?.id))
watch([teamId, everyone], ([nextTeam, nextAll], [prevTeam, prevAll]) => {
  if (!prevAll && !prevTeam) return
  if (nextTeam === prevTeam && nextAll === prevAll) return
  selected.value = ''
  page.value = 1
})

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/clusters', () => ({
    params: {
      query: {
        team_id: teamId.value,
        all: everyone.value,
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  enabled: () => everyone.value || !!teamId.value,
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some(({ phase }) => TRANSITIONAL.has(phase)) ? 3_000 : 15_000,
})
const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  ...(everyone.value ? [{ key: 'team', label: t('team.label') }] : []),
  { key: 'nodes', label: t('modules.cluster.size') },
  { key: 'phase', label: t('common.status') },
])

const path = (cluster: Cluster) => ({ params: { path: { cluster_id: cluster.id } } })
const invalidate = ['clusters', 'workspaces', 'teams'] as const
const start = useAction(
  (cluster: Cluster) => unwrap(api.POST('/v1/clusters/{cluster_id}/start', path(cluster))),
  { invalidate: [...invalidate], success: ({ name }) => t('modules.cluster.started', { name }) },
)
const stop = useAction(
  (cluster: Cluster) => unwrap(api.POST('/v1/clusters/{cluster_id}/stop', path(cluster))),
  { invalidate: [...invalidate], success: ({ name }) => t('modules.cluster.stopped', { name }) },
)
const remove = useAction(
  (cluster: Cluster) => unwrap(api.DELETE('/v1/clusters/{cluster_id}', path(cluster))),
  {
    invalidate: [...invalidate, 'volumes'],
    success: ({ name }) => t('modules.cluster.deleted', { name }),
    done: () => (selected.value = ''),
  },
)
async function confirmRemove(cluster: Cluster) {
  const confirmed = await confirm({
    title: t('modules.cluster.deleteTitle', { name: cluster.name }),
    body: t('modules.cluster.deleteBody'),
    action: t('common.delete'),
  })
  if (confirmed) remove.mutate(cluster)
}
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(cluster) => cluster.id"
    :row-label="(cluster) => cluster.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    clickable
    @retry="refetch()"
    @open="(cluster) => (selected = cluster.id)"
  >
    <template #toolbar>
      <Button :as="RouterLink" :to="{ name: 'cluster-new' }" class="ml-auto">
        <Plus />{{ t('modules.cluster.create') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <Button variant="link" class="text-foreground h-auto p-0" @click.stop="selected = row.id">
        {{ row.name }}
      </Button>
      <p v-if="row.desired === 'stopped' && row.stop_reason" class="text-muted-foreground text-xs">
        {{ t(`modules.cluster.reason.${row.stop_reason}`) }}
      </p>
    </template>
    <template #cell-team="{ row }">
      {{ row.personal ? t('team.personalOf', { name: row.team_name }) : row.team_name }}
    </template>
    <template #cell-nodes="{ row }">
      <span class="tabular-nums">{{ row.nodes.length }}</span>
    </template>
    <template #cell-phase="{ row }">
      <PhaseBadge :phase="row.phase" />
    </template>
    <template #actions="{ row }">
      <template v-if="row.phase !== 'deleting'">
        <template v-if="canMaintain(row)">
          <IconButton
            v-if="row.desired === 'stopped'"
            :label="t('workspace.start')"
            @click="start.mutate(row)"
            ><Play
          /></IconButton>
          <IconButton v-else :label="t('workspace.stop')" @click="stop.mutate(row)"
            ><CircleStop
          /></IconButton>
        </template>
        <IconButton
          v-if="canAccess(row)"
          :label="t('common.edit')"
          @click="router.push({ name: 'cluster-edit', params: { id: row.id } })"
          ><Pencil
        /></IconButton>
        <IconButton v-if="canMaintain(row)" :label="t('common.delete')" @click="confirmRemove(row)"
          ><Trash2
        /></IconButton>
      </template>
    </template>
    <template #empty>
      <State
        :icon="Boxes"
        :title="t('modules.cluster.emptyTitle')"
        :body="t('modules.cluster.emptyBody')"
      >
        <Button :as="RouterLink" :to="{ name: 'cluster-new' }">
          <Plus />{{ t('modules.cluster.create') }}
        </Button>
      </State>
    </template>
  </DataTable>
  <ClusterDetail
    :id="selected"
    @close="selected = ''"
    @start="start.mutate"
    @stop="stop.mutate"
    @remove="confirmRemove"
  />
</template>
