<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleStop, Play, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { useAction } from '@/composables/action'
import { mountable } from '@/lib/volumes'

type Cluster = Schemas['ClusterOut']
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ close: []; start: [Cluster]; stop: [Cluster]; remove: [Cluster] }>()
const { t } = useI18n()

const shown = computed({
  get: () => !!props.id,
  set: (open) => !open && emit('close'),
})
const { data: cluster } = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}', () => ({ params: { path: { cluster_id: props.id } } })),
  enabled: () => !!props.id,
  refetchInterval: 3_000,
})
// Shared volumes of its team that its worker may mount.
const { data: volumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: { query: { team_id: cluster.value?.team_id, limit: 200 } },
  })),
  enabled: () => !!cluster.value,
  select: (page) =>
    page.items.filter(
      (volume) => volume.shared && mountable(volume, undefined, cluster.value?.worker_id),
    ),
})

const none = ''
const shared = ref<Schemas['Mount']>({ volume_id: none, mount_path: '/shared', read_only: false })
watch(
  () => cluster.value?.shared,
  (current) =>
    (shared.value = {
      ...(current ?? { volume_id: none, mount_path: '/shared', read_only: false }),
    }),
  { immediate: true },
)
const changed = computed(
  () =>
    JSON.stringify(shared.value.volume_id ? shared.value : null) !==
    JSON.stringify(cluster.value?.shared ?? null),
)
const share = useAction(
  () =>
    unwrap(
      api.PUT('/v1/clusters/{cluster_id}/shared', {
        params: { path: { cluster_id: props.id } },
        body: { shared: shared.value.volume_id ? shared.value : null },
      }),
    ),
  {
    invalidate: ['clusters', 'workspaces', 'volumes'],
    success: () => t('modules.cluster.sharedSaved'),
  },
)
</script>

<template>
  <Modal v-model:open="shown" side="right" :title="cluster?.name ?? ''">
    <div v-if="cluster" class="space-y-6">
      <div class="flex items-center gap-2">
        <PhaseBadge :phase="cluster.phase" />
        <span class="flex-1" />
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
        <IconButton :label="t('common.delete')" @click="emit('remove', cluster)"
          ><Trash2
        /></IconButton>
      </div>
      <p
        v-if="cluster.desired === 'stopped' && cluster.stop_reason"
        class="bg-warning/10 text-warning rounded-lg p-3"
      >
        {{ t(`modules.cluster.reason.${cluster.stop_reason}`) }}
      </p>

      <section class="space-y-2.5">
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
              <p v-if="node.status_message" class="text-muted-foreground truncate text-xs">
                {{ node.status_message }}
              </p>
            </div>
            <PhaseBadge :phase="node.phase" />
          </li>
        </ul>
      </section>

      <section class="space-y-2.5">
        <h3 class="font-semibold">{{ t('modules.cluster.shared') }}</h3>
        <form class="space-y-2" @submit.prevent="share.mutate()">
          <OptionSelect
            v-model="shared.volume_id"
            :aria-label="t('modules.cluster.shared')"
            :options="[
              { value: none, label: t('modules.cluster.noShared') },
              ...(volumes ?? []).map(({ id, name }) => ({ value: id, label: name })),
            ]"
          />
          <div v-if="shared.volume_id" class="flex items-center gap-2">
            <Input
              v-model="shared.mount_path"
              required
              pattern="/\S*"
              class="flex-1 font-mono"
              :aria-label="t('volume.mountPath')"
            />
            <label class="flex items-center gap-2 text-[13px]">
              <Switch v-model="shared.read_only" />{{ t('volume.readOnly') }}
            </label>
          </div>
          <div v-if="changed" class="flex items-center gap-3">
            <Button type="submit" size="sm" :loading="share.isPending.value">{{
              t('common.save')
            }}</Button>
            <span v-if="cluster.desired === 'running'" class="text-muted-foreground text-xs">{{
              t('modules.cluster.restartNote')
            }}</span>
          </div>
        </form>
      </section>
    </div>
  </Modal>
</template>
