<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  CircleAlert,
  ExternalLink,
  Pencil,
  Play,
  CircleStop,
  Trash2,
  Unplug,
} from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import PhaseBadge from '@/components/PhaseBadge.vue'
import StatusNote from '@/components/StatusNote.vue'
import PluginSlot from '@/components/plugins/PluginSlot.vue'
import VariablesSection from '@/components/VariablesSection.vue'
import WorkspaceFiles from '@/components/WorkspaceFiles.vue'
import WorkspaceTasks from '@/components/WorkspaceTasks.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useWorkspaceActions } from '@/composables/workspaceActions'
import { errorText } from '@/i18n/errors'
import { cores, dateTime, duration, size } from '@/lib/format'
import { TRANSITIONAL } from '@/lib/phase'

const id = defineModel<string>('id', { required: true })

const { t, locale } = useI18n()
const { can } = useMe()
const { start, stop, confirmRemove, open } = useWorkspaceActions()
const { title: tierTitle } = useAccelerators()

const shown = computed({ get: () => !!id.value, set: (value) => value || (id.value = '') })
const path = computed(() => ({ workspace_id: id.value }))

const { data: workspace, error } = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({ params: { path: path.value } })),
  enabled: shown,
  refetchInterval: ({ state }) => (TRANSITIONAL.has(state.data?.phase ?? '') ? 3_000 : 15_000),
})
const templateId = computed(() => workspace.value?.template_id)
const teamId = computed(() => workspace.value?.team_id)
const { data: template } = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({
    params: { path: { template_id: templateId.value ?? '' } },
  })),
  enabled: () => !!templateId.value,
  retry: false,
})
const { data: volumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: {
      query: {
        team_id: teamId.value,
        all: can('storage:read') || can('storage:manage'),
        limit: 500,
      },
    },
  })),
  select: (page) => page.items,
  enabled: () => !!teamId.value,
})
const attached = computed(() => volumes.value?.filter((volume) => volume.workspace_id === id.value))
// A page served over HTTPS may not call a worker that is not: browsers block it.
const insecure = (url: string) => window.location.protocol === 'https:' && url.startsWith('http:')

// Only volumes on the workspace's own worker mount.
const attachable = computed(
  () =>
    volumes.value?.filter(
      (volume) => !volume.workspace_id && volume.worker_id === workspace.value?.worker.id,
    ) ?? [],
)

const facts = computed(() => {
  const ws = workspace.value
  if (!ws) return []
  return [
    [t('resources.cpu_m'), `${cores(ws.cpu_m, locale.value)} vCPU`],
    [t('resources.memory_mb'), size(ws.memory_mb, locale.value)],
    ...(ws.gpu ? [[t('resources.gpu'), `${ws.gpu} × ${tierTitle(ws.accelerator)}`]] : []),
    ...(ws.shm_mb ? [[t('workspace.shm'), size(ws.shm_mb, locale.value)]] : []),
    [
      t('workspace.idleTimeout'),
      ws.idle_timeout_s ? duration(ws.idle_timeout_s, locale.value) : t('workspace.idleNever'),
    ],
    [
      t('workspace.template'),
      template.value
        ? `${template.value.name}${ws.template_revision ? ` · #${ws.template_revision}` : ''}`
        : '—',
    ],
    [t('workspace.image'), ws.image],
    [t('workspace.worker'), ws.worker.title || ws.worker.name],
    [t('team.label'), ws.personal ? t('team.personalOf', { name: ws.team_name }) : ws.team_name],
    [t('workspace.creator'), ws.creator_name || '—'],
    [t('common.created'), dateTime(ws.created_at, locale.value)],
  ] as [string, string][]
})

const pages = computed(() =>
  (workspace.value?.endpoints ?? []).filter(({ protocol }) => protocol === 'http'),
)
const sshConfig = computed(() => {
  const ws = workspace.value
  const tunnel = ws?.endpoints.find(({ protocol }) => protocol === 'ssh')
  if (!ws || !tunnel?.url) return ''
  const url = new URL(tunnel.url)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.pathname = url.pathname.replace(/\/?$/, '/')
  return [
    `Host idekube-${ws.id}`,
    '  User idekube',
    `  ProxyCommand websocat --binary ${url}`,
  ].join('\n')
})

const volumeId = ref('')
const mountPath = ref('')
const invalidate: Resource[] = ['volumes', 'workspaces']
const attach = useAction(
  () =>
    unwrap(
      api.PUT('/v1/workspaces/{workspace_id}/volumes/{volume_id}', {
        params: { path: { ...path.value, volume_id: volumeId.value } },
        body: { mount_path: mountPath.value },
      }),
    ),
  {
    invalidate,
    success: () => t('volume.attached'),
    done: () => (volumeId.value = mountPath.value = ''),
  },
)
const detach = useAction(
  (volume: Schemas['VolumeOut']) =>
    unwrap(
      api.DELETE('/v1/workspaces/{workspace_id}/volumes/{volume_id}', {
        params: { path: { ...path.value, volume_id: volume.id } },
      }),
    ),
  { invalidate, success: ({ name }) => t('volume.detached', { name }) },
)

async function remove() {
  if (await confirmRemove(workspace.value!)) id.value = ''
}
</script>

<template>
  <Modal v-model:open="shown" side="right" :title="workspace?.name ?? t('workspace.details')">
    <State
      v-if="error"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    />
    <div v-else-if="workspace" class="space-y-7">
      <section class="space-y-3">
        <div class="flex flex-wrap items-center gap-2">
          <PhaseBadge :phase="workspace.phase" />
          <span class="flex-1" />
          <Button
            v-if="workspace.phase === 'running' && workspace.url"
            size="sm"
            @click="open(workspace)"
          >
            <ExternalLink />{{ t('workspace.open') }}
          </Button>
          <Button
            v-if="workspace.desired === 'running'"
            variant="outline"
            size="sm"
            :loading="stop.isPending.value"
            @click="stop.mutate(workspace)"
          >
            <CircleStop />{{ t('workspace.stop') }}
          </Button>
          <Button
            v-else
            variant="outline"
            size="sm"
            :loading="start.isPending.value"
            @click="start.mutate(workspace)"
          >
            <Play />{{ t('workspace.start') }}
          </Button>
          <IconButton
            :as="RouterLink"
            :to="{ name: 'workspace-edit', params: { id: workspace.id } }"
            :label="t('common.edit')"
            ><Pencil
          /></IconButton>
          <IconButton :label="t('common.delete')" @click="remove"><Trash2 /></IconButton>
        </div>
        <StatusNote :resource="workspace" block />
        <p v-if="!workspace.worker.online" class="bg-warning/10 text-warning rounded-lg p-3">
          {{ t('workspace.workerOffline') }}
        </p>
      </section>

      <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2.5">
        <template v-for="[label, value] in facts" :key="label">
          <dt class="text-muted-foreground">{{ label }}</dt>
          <dd class="min-w-0 break-words">{{ value }}</dd>
        </template>
      </dl>

      <section class="space-y-2.5">
        <h3 class="font-semibold">{{ t('workspace.connect') }}</h3>
        <p v-if="!workspace.url" class="text-muted-foreground">{{ t('workspace.noDomain') }}</p>
        <template v-else>
          <CopyBlock :text="workspace.url" />
          <ul v-if="pages.length" class="flex flex-wrap gap-2">
            <li v-for="endpoint in pages" :key="endpoint.path">
              <Button
                variant="outline"
                size="sm"
                :disabled="workspace.phase !== 'running'"
                @click="open(workspace, endpoint.path)"
              >
                <ExternalLink />{{ endpoint.name }}
              </Button>
            </li>
          </ul>
          <template v-if="sshConfig">
            <p class="text-muted-foreground pt-1">{{ t('workspace.sshHint') }}</p>
            <CopyBlock :text="sshConfig" />
          </template>
        </template>
      </section>

      <section class="space-y-2.5">
        <h3 class="font-semibold">{{ t('nav.volumes') }}</h3>
        <ul class="border-border divide-border divide-y rounded-lg border">
          <li
            v-for="volume in attached"
            :key="volume.id"
            class="flex items-center gap-3 py-1.5 pr-1.5 pl-3"
          >
            <div class="min-w-0 flex-1">
              <p class="flex items-center gap-2 font-medium">
                <span class="truncate">{{ volume.name }}</span>
                <Badge v-if="volume.auto_delete" variant="muted">{{ t('volume.home') }}</Badge>
              </p>
              <p class="text-muted-foreground truncate font-mono text-xs">
                {{ volume.mount_path }}
              </p>
            </div>
            <span class="text-muted-foreground whitespace-nowrap tabular-nums">{{
              size(volume.size_mb, locale)
            }}</span>
            <IconButton :label="t('volume.detach')" @click="detach.mutate(volume)"
              ><Unplug
            /></IconButton>
          </li>
          <li v-if="attached?.length === 0" class="text-muted-foreground px-3 py-3">
            {{ t('volume.noneAttached') }}
          </li>
        </ul>
        <form
          v-if="attachable.length"
          class="grid grid-cols-[1fr_1fr_auto] items-center gap-2"
          @submit.prevent="attach.mutate()"
        >
          <OptionSelect
            v-model="volumeId"
            :aria-label="t('volume.volume')"
            :placeholder="t('volume.pick')"
            :options="attachable.map(({ id, name }) => ({ value: id, label: name }))"
            required
          />
          <Input
            v-model="mountPath"
            required
            pattern="/.+"
            placeholder="/data"
            class="font-mono"
            :aria-label="t('volume.mountPath')"
          />
          <Button variant="outline" type="submit" :loading="attach.isPending.value">{{
            t('volume.attach')
          }}</Button>
        </form>
        <p v-if="workspace.desired === 'running'" class="text-muted-foreground text-xs">
          {{ t('volume.restartNote') }}
        </p>
      </section>

      <template v-if="workspace.phase === 'running' && workspace.url">
        <p v-if="insecure(workspace.url)" class="text-muted-foreground">
          {{ t('files.insecure') }}
        </p>
        <template v-else>
          <WorkspaceTasks :workspace="workspace.id" />
          <WorkspaceFiles :workspace="workspace.id" />
        </template>
      </template>

      <VariablesSection
        :workspace="workspace.id"
        :title="t('variables.workspaceTitle')"
        :hint="t('variables.workspaceHint')"
      />

      <PluginSlot name="workspace.detail" :workspace="workspace" />
    </div>
  </Modal>
</template>
