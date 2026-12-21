<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, CircleStop, Pencil, Play, Trash2 } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import type { Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import StatusNote from '@/components/StatusNote.vue'
import VariablesSection from '@/components/VariablesSection.vue'
import Reachability from '@/modules/network/Reachability.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import State from '@/components/common/State.vue'
import { useWorkspaceAccess } from '@/composables/team'
import { useVolumesById } from '@/composables/volumes'
import { errorText } from '@/i18n/errors'
import { TRANSITIONAL } from '@/lib/phase'

type Cluster = Schemas['ClusterOut']
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ close: []; start: [Cluster]; stop: [Cluster]; remove: [Cluster] }>()
const { t } = useI18n()
const router = useRouter()
const { canAccess: mayAccess, canMaintain: mayMaintain } = useWorkspaceAccess()

const shown = computed({
  get: () => !!props.id,
  set: (open) => !open && emit('close'),
})
const {
  data: cluster,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}', () => ({ params: { path: { cluster_id: props.id } } })),
  enabled: () => !!props.id,
  refetchInterval: ({ state }) => (TRANSITIONAL.has(state.data?.phase ?? '') ? 3_000 : 15_000),
})
// The volumes every node mounts, resolved directly by ID so teams with >200
// volumes or cross-team shared mounts still show names.
const volumes = useVolumesById(() => cluster.value?.mounts.map(({ volume_id }) => volume_id) ?? [])
const mounts = computed(() =>
  (cluster.value?.mounts ?? []).map((mount) => ({
    ...mount,
    name: volumes.value.find(({ id }) => id === mount.volume_id)?.name,
  })),
)
const available = computed(
  () => cluster.value?.phase !== 'deleting' && !!cluster.value?.nodes.length,
)
const canAccess = computed(() => available.value && !!cluster.value && mayAccess(cluster.value))
const canMaintain = computed(() => available.value && !!cluster.value && mayMaintain(cluster.value))
</script>

<template>
  <Modal v-model:open="shown" side="right" :title="cluster?.name ?? t('modules.cluster.title')">
    <State
      v-if="error"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    >
      <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
    </State>
    <div v-else-if="cluster" class="space-y-6">
      <div class="flex items-center gap-2">
        <PhaseBadge :phase="cluster.phase" />
        <span class="flex-1" />
        <template v-if="canMaintain">
          <Button
            v-if="cluster.desired === 'stopped'"
            variant="outline"
            size="sm"
            @click="emit('start', cluster)"
            ><Play />{{ t('workspace.start') }}</Button
          >
          <Button v-else variant="outline" size="sm" @click="emit('stop', cluster)"
            ><CircleStop />{{ t('workspace.stop') }}</Button
          >
        </template>
        <IconButton
          v-if="canAccess"
          :label="t('common.edit')"
          @click="router.push({ name: 'cluster-edit', params: { id: cluster.id } })"
          ><Pencil
        /></IconButton>
        <IconButton v-if="canMaintain" :label="t('common.delete')" @click="emit('remove', cluster)"
          ><Trash2
        /></IconButton>
      </div>
      <p v-if="cluster.description" class="text-muted-foreground">{{ cluster.description }}</p>
      <p
        v-if="cluster.desired === 'stopped' && cluster.stop_reason"
        class="bg-warning/10 text-warning rounded-lg p-3"
      >
        {{ t(`modules.cluster.reason.${cluster.stop_reason}`) }}
      </p>

      <section v-if="cluster.nodes.length" class="space-y-2.5">
        <h3 class="font-semibold">{{ t('modules.cluster.nodes') }}</h3>
        <ul class="border-border divide-border divide-y rounded-lg border">
          <li
            v-for="node in cluster.nodes"
            :key="node.workspace_id"
            class="flex items-center gap-3 px-3 py-2"
          >
            <span class="text-muted-foreground w-14 font-mono text-xs">{{
              t('modules.cluster.node', { rank: node.rank })
            }}</span>
            <div class="min-w-0 flex-1">
              <RouterLink
                :to="{ name: 'workspaces', query: { ws: node.workspace_id } }"
                class="hover:text-primary block truncate font-medium hover:underline"
                >{{ node.name }}</RouterLink
              >
              <StatusNote :resource="node" />
            </div>
            <PhaseBadge :phase="node.phase" />
          </li>
        </ul>
      </section>

      <section v-if="mounts.length" class="space-y-2.5">
        <h3 class="font-semibold">{{ t('modules.cluster.shared') }}</h3>
        <p
          v-for="mount in mounts"
          :key="mount.mount_path"
          class="flex flex-wrap items-center gap-2"
        >
          <span class="font-medium">{{ mount.name ?? mount.volume_id }}</span>
          <span class="text-muted-foreground font-mono text-xs">{{ mount.mount_path }}</span>
          <span v-if="mount.sub_path" class="text-muted-foreground font-mono text-xs">{{
            t('volume.subPathValue', { path: mount.sub_path })
          }}</span>
          <Badge v-if="mount.read_only" variant="soft">{{ t('volume.readOnly') }}</Badge>
        </p>
      </section>

      <VariablesSection
        v-if="canAccess"
        :cluster="cluster.id"
        :title="t('variables.workspaceTitle')"
        :hint="t('modules.cluster.variablesHint')"
      />

      <Reachability
        v-if="available"
        :owner="{ kind: 'cluster', id: cluster.id }"
        :team="cluster.team_id"
        :apart="cluster.nodes.map(({ workspace_id }) => workspace_id)"
        :locked="!canAccess"
      />
    </div>
    <div v-else class="space-y-4" aria-busy="true">
      <Skeleton class="h-8 w-40" />
      <Skeleton class="h-24 w-full" />
      <Skeleton class="h-32 w-full" />
    </div>
  </Modal>
</template>
