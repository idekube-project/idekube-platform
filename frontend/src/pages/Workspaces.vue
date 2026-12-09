<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import {
  Box,
  EllipsisVertical,
  ExternalLink,
  Pencil,
  Play,
  Plus,
  RotateCw,
  CircleStop,
  Trash2,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import StatusNote from '@/components/StatusNote.vue'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import IconButton from '@/components/common/IconButton.vue'
import ActionMenu from '@/components/common/ActionMenu.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import WorkspaceDetail from '@/components/WorkspaceDetail.vue'
import { reportBatch, useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useTeam, useTeamDetail, useWorkspaceAccess } from '@/composables/team'
import { useFilter, usePaging, useQueryParam } from '@/composables/urlState'
import { useWorkspaceActions } from '@/composables/workspaceActions'
import { cores, relativeTime, size } from '@/lib/format'
import { PHASES, TRANSITIONAL } from '@/lib/phase'

type Workspace = Schemas['WorkspaceOut']
type BatchAction = Schemas['WorkspaceBatch']['action']

const { t, locale } = useI18n()
const router = useRouter()

const q = useFilter('q')
const phase = useFilter('phase')
const detailId = useQueryParam('ws')
const { page, pageSize, offset } = usePaging()
const { current, everyone } = useTeam()
const teamId = computed(() => (everyone.value ? undefined : current.value?.id))

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/workspaces', () => ({
    params: {
      query: {
        q: q.value || undefined,
        phase: phase.value || undefined,
        all: everyone.value,
        team_id: teamId.value,
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  enabled: () => everyone.value || !!teamId.value,
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some((workspace) => TRANSITIONAL.has(workspace.phase)) ? 3_000 : 15_000,
})
const { data: team } = useTeamDetail(() => (everyone.value ? undefined : teamId.value), 15_000)
const usage = computed(() => team.value?.usage)
const showCreator = computed(() => everyone.value || current.value?.personal === false)

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'phase', label: t('common.status') },
  { key: 'resources', label: t('workspace.resources'), class: 'hidden md:table-cell' },
  ...(showCreator.value
    ? [
        {
          key: 'owner',
          label: t(everyone.value ? 'workspace.teamAndCreator' : 'workspace.creator'),
        },
      ]
    : []),
  { key: 'active', label: t('workspace.lastActive'), class: 'hidden lg:table-cell' },
])

const resources = (workspace: Workspace) =>
  [
    `${cores(workspace.cpu_m, locale.value)} vCPU`,
    size(workspace.memory_mb, locale.value),
    workspace.gpu ? `${workspace.gpu} GPU` : '',
  ]
    .filter(Boolean)
    .join(' · ')

const { start, stop, restart, isPending, confirmRemove, open, managedNote } = useWorkspaceActions()
const { canAccess, canMaintain } = useWorkspaceAccess()

const editRoute = (workspace: Workspace) => ({
  name: 'workspace-edit',
  params: { id: workspace.id },
})
const rowMenu = (workspace: Workspace) => [
  ...(canAccess(workspace)
    ? [{ label: t('common.edit'), icon: Pencil, select: () => router.push(editRoute(workspace)) }]
    : []),
  {
    label: t('common.delete'),
    icon: Trash2,
    danger: true,
    select: () => {
      void confirmRemove(workspace)
    },
  },
]

const selected = ref<string[]>([])
watch([teamId, everyone], ([nextTeam, nextAll], [prevTeam, prevAll]) => {
  if (!prevAll && !prevTeam) return
  if (nextTeam === prevTeam && nextAll === prevAll) return
  selected.value = []
  detailId.value = ''
  q.value = ''
  phase.value = ''
  page.value = 1
})
const nameOf = (id: string) =>
  data.value?.items.find((workspace) => workspace.id === id)?.name ?? id
const batch = useAction(
  async (action: BatchAction) => {
    const ids = selected.value
    const result = await unwrap(api.POST('/v1/workspaces/batch', { body: { ids, action } }))
    reportBatch(result, `workspace.${action}`, nameOf)
    if (action === 'delete') selected.value = Object.keys(result.failed)
  },
  { invalidate: ['workspaces', 'teams', 'volumes'] },
)
async function batchDelete() {
  const confirmed = await confirm({
    title: t('workspace.deleteManyTitle', selected.value.length),
    body: `${selected.value.map(nameOf).join(', ')}\n\n${t('workspace.deleteBody')}`,
    action: t('workspace.delete', selected.value.length),
  })
  if (confirmed) batch.mutate('delete')
}

function resetFilters() {
  q.value = ''
  phase.value = ''
}
</script>

<template>
  <section
    v-if="usage"
    class="border-border bg-card rounded-xl border px-5 py-4"
    :aria-label="t('usage.title')"
  >
    <UsageMeters :usage />
  </section>

  <DataTable
    v-model:page="page"
    v-model:selected="selected"
    :columns
    :rows="data?.items"
    :row-key="(workspace) => workspace.id"
    :row-label="(workspace) => workspace.name"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!(q || phase)"
    selectable
    :can-select="
      (workspace) => workspace.phase !== 'deleting' && !workspace.managed && canMaintain(workspace)
    "
    clickable
    @open="(workspace) => (detailId = workspace.id)"
    @retry="refetch()"
    @reset="resetFilters"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('workspace.search')" />
      <div class="w-40">
        <OptionSelect
          v-model="phase"
          :aria-label="t('common.status')"
          :options="[
            { value: '', label: t('workspace.anyPhase') },
            ...PHASES.map((value) => ({ value, label: t(`phase.${value}`) })),
          ]"
        />
      </div>
      <Button :as="RouterLink" :to="{ name: 'workspace-new' }" class="ml-auto">
        <Plus />{{ t('workspace.create') }}
      </Button>
    </template>
    <template #selection>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="batch.mutate('start')"
      >
        <Play />{{ t('workspace.start') }}
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="batch.mutate('restart')"
      >
        <RotateCw />{{ t('workspace.restart') }}
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="batch.mutate('stop')"
      >
        <CircleStop />{{ t('workspace.stop') }}
      </Button>
      <Button variant="outline" size="sm" :disabled="batch.isPending.value" @click="batchDelete">
        <Trash2 />{{ t('common.delete') }}
      </Button>
    </template>

    <template #cell-name="{ row }">
      <span class="flex items-center gap-2">
        <Button variant="link" class="text-foreground h-auto p-0" @click.stop="detailId = row.id">
          {{ row.name }}
        </Button>
        <ModuleSlot name="workspace.badge" :workspace="row" />
      </span>
    </template>
    <template #cell-phase="{ row }">
      <PhaseBadge :phase="row.phase" />
      <StatusNote :resource="row" />
    </template>
    <template #cell-resources="{ row }">
      <span class="text-muted-foreground whitespace-nowrap tabular-nums">{{ resources(row) }}</span>
    </template>
    <template #cell-owner="{ row }">
      <p v-if="everyone" class="font-medium">
        {{ row.personal ? t('team.personalOf', { name: row.team_name }) : row.team_name }}
      </p>
      <p :class="everyone && 'text-muted-foreground text-xs'">{{ row.creator_name || '—' }}</p>
    </template>
    <template #cell-active="{ row }">
      <span class="text-muted-foreground whitespace-nowrap">
        {{ relativeTime(row.last_active_at, locale) }}
      </span>
    </template>
    <template #actions="{ row }">
      <template v-if="row.phase !== 'deleting'">
        <Button
          v-if="row.phase === 'running' && row.url && canAccess(row)"
          variant="outline"
          size="sm"
          @click="open(row)"
        >
          <ExternalLink />{{ t('workspace.open') }}
        </Button>
        <template v-if="canMaintain(row)">
          <template v-if="row.desired === 'running'">
            <IconButton
              :label="t('workspace.restart')"
              :blocked="managedNote(row)"
              :loading="isPending(row.id, 'restart')"
              :disabled="isPending(row.id)"
              @click="restart.mutate(row)"
            >
              <RotateCw />
            </IconButton>
            <IconButton
              :label="t('workspace.stop')"
              :blocked="managedNote(row)"
              :loading="isPending(row.id, 'stop')"
              :disabled="isPending(row.id)"
              @click="stop.mutate(row)"
            >
              <CircleStop />
            </IconButton>
          </template>
          <IconButton
            v-else
            :label="t('workspace.start')"
            :blocked="managedNote(row)"
            :loading="isPending(row.id, 'start')"
            :disabled="isPending(row.id)"
            @click="start.mutate(row)"
            ><Play
          /></IconButton>
          <ActionMenu v-if="!row.managed" :items="rowMenu(row)">
            <IconButton :label="t('table.moreActions', { name: row.name })"
              ><EllipsisVertical
            /></IconButton>
          </ActionMenu>
        </template>
      </template>
    </template>
    <template #empty>
      <State :icon="Box" :title="t('workspace.emptyTitle')" :body="t('workspace.emptyBody')">
        <Button :as="RouterLink" :to="{ name: 'workspace-new' }">
          <Plus />{{ t('workspace.create') }}
        </Button>
      </State>
    </template>
  </DataTable>

  <WorkspaceDetail v-model:id="detailId" />
</template>
