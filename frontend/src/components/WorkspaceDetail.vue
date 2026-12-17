<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  CircleAlert,
  CircleStop,
  Clock,
  ExternalLink,
  Pencil,
  Play,
  RotateCw,
  Trash2,
} from 'lucide-vue-next'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { apiQuery, locationsQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import PhaseBadge from '@/components/PhaseBadge.vue'
import StatusNote from '@/components/StatusNote.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import VariablesSection from '@/components/VariablesSection.vue'
import WorkspaceFiles from '@/components/WorkspaceFiles.vue'
import WorkspaceTasks from '@/components/WorkspaceTasks.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'
import IconButton from '@/components/common/IconButton.vue'
import QueryFailure from '@/components/common/QueryFailure.vue'
import State from '@/components/common/State.vue'
import { useAccelerators } from '@/composables/accelerators'
import { useMe } from '@/composables/me'
import { useWorkspaceAccess } from '@/composables/team'
import { useWorkspaceMounts } from '@/composables/volumes'
import { useWorkspaceActions } from '@/composables/workspaceActions'
import { diagnosticText } from '@/i18n/errors'
import { cores, dateTime, duration, relativeTime, size } from '@/lib/format'
import { classifyWorkspace, TRANSITIONAL } from '@/lib/phase'

const id = defineModel<string>('id', { required: true })

const { t, locale } = useI18n()
const { can } = useMe()
const { canAccess: mayAccess, canMaintain: mayMaintain } = useWorkspaceAccess()
const { start, stop, restart, isPending, confirmRemove, open, managedNote } = useWorkspaceActions()
const { title: tierTitle } = useAccelerators()

const shown = computed({ get: () => !!id.value, set: (value) => value || (id.value = '') })
const path = computed(() => ({ workspace_id: id.value }))

const { data: locations } = useQuery(locationsQuery)
const {
  data: workspace,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({ params: { path: path.value } })),
  enabled: shown,
  refetchInterval: ({ state }) => (TRANSITIONAL.has(state.data?.phase ?? '') ? 3_000 : 15_000),
})
const templateId = computed(() => workspace.value?.template_id)
const { data: template } = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({
    params: { path: { template_id: templateId.value ?? '' } },
  })),
  enabled: () => !!templateId.value,
  retry: false,
})
const {
  volumes,
  attached,
  incomplete,
  writable: writableMounts,
  error: mountsError,
  refetch: retryMounts,
} = useWorkspaceMounts(() => workspace.value, true)
function reloadMounts() {
  void refetch()
  void retryMounts()
}

// A page served over HTTPS may not call a worker that is not: browsers block it.
const insecure = (url: string) => window.location.protocol === 'https:' && url.startsWith('http:')

// Ticks every second while the drawer is open and the workspace is running so
// uptime and reclamation countdowns stay live.
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
watch(
  () => shown.value && workspace.value?.desired === 'running',
  (tick) => {
    clearInterval(timer)
    timer = undefined
    if (!tick) return
    now.value = Date.now()
    timer = setInterval(() => {
      now.value = Date.now()
    }, 1000)
  },
  { immediate: true },
)
onUnmounted(() => clearInterval(timer))

function remainingSeconds(iso: string | null | undefined): number | null {
  if (!iso) return null
  return Math.max(0, Math.floor((new Date(iso).getTime() - now.value) / 1000))
}

const idleRemainingS = computed(() => remainingSeconds(workspace.value?.idle_stop_at))
const maxRuntimeRemainingS = computed(() => remainingSeconds(workspace.value?.max_runtime_stop_at))
const hasCountdown = computed(
  () =>
    workspace.value?.desired === 'running' &&
    (!!workspace.value.idle_stop_at || !!workspace.value.max_runtime_stop_at),
)
const countdownUrgent = computed(() => {
  const soonest = Math.min(
    idleRemainingS.value ?? Number.POSITIVE_INFINITY,
    maxRuntimeRemainingS.value ?? Number.POSITIVE_INFINITY,
  )
  return soonest <= 300 || workspace.value?.idle_stop_reason === 'disconnected'
})
const formatRemaining = (seconds: number | null) =>
  seconds && seconds > 0 ? duration(seconds, locale.value) : t('workspace.stoppingSoon')

interface Fact {
  label: string
  value: string
  mono?: boolean
}

const facts = computed<Fact[]>(() => {
  const ws = workspace.value
  if (!ws) return []
  const idleParts: string[] = [
    ws.effective_idle_timeout_s
      ? duration(ws.effective_idle_timeout_s, locale.value)
      : t('workspace.idleNever'),
  ]
  if (
    ws.effective_idle_timeout_s > 0 &&
    (ws.idle_timeout_s === 0 || ws.effective_idle_timeout_s < ws.idle_timeout_s)
  ) {
    idleParts.push(t('workspace.cappedByTeam'))
  }
  if (ws.strict_idle) idleParts.push(t('workspace.strictIdleBadge'))

  const uptimeSeconds = ws.started_at
    ? Math.max(0, Math.floor((now.value - new Date(ws.started_at).getTime()) / 1000))
    : null

  const templateValue = template.value
    ? [
        template.value.name,
        ws.template_revision ? `#${ws.template_revision}` : '',
        ws.latest_revision && ws.template_revision && ws.latest_revision > ws.template_revision
          ? t('workspace.newerRevision', { revision: ws.latest_revision })
          : '',
        ws.required_revision
          ? t('workspace.requiredRevisionShort', { revision: ws.required_revision })
          : '',
      ]
        .filter(Boolean)
        .join(' · ')
    : '—'

  return [
    { label: t('workspace.id'), value: ws.id, mono: true },
    { label: t('resources.cpu_m'), value: `${cores(ws.cpu_m, locale.value)} vCPU` },
    { label: t('resources.memory_mb'), value: size(ws.memory_mb, locale.value) },
    ...(ws.gpu
      ? [{ label: t('resources.gpu'), value: `${ws.gpu} × ${tierTitle(ws.accelerator)}` }]
      : []),
    ...(ws.shm_mb ? [{ label: t('workspace.shm'), value: size(ws.shm_mb, locale.value) }] : []),
    ...(ws.bandwidth_mbps
      ? [{ label: t('workspace.bandwidth'), value: `${ws.bandwidth_mbps} ${t('units.megabits')}` }]
      : []),
    { label: t('workspace.idleTimeout'), value: idleParts.join(' · ') },
    ...(ws.strict_idle && ws.disconnect_timeout_s > 0
      ? [
          {
            label: t('workspace.disconnectTimeout'),
            value: [
              duration(ws.disconnect_timeout_s, locale.value),
              ws.disconnected_at
                ? t('workspace.disconnectedSince', {
                    when: relativeTime(ws.disconnected_at, locale.value, now.value),
                  })
                : '',
            ]
              .filter(Boolean)
              .join(' · '),
          },
        ]
      : []),
    ...(ws.effective_max_runtime_s > 0
      ? [
          {
            label: t('workspace.maxRuntime'),
            value: duration(ws.effective_max_runtime_s, locale.value),
          },
        ]
      : []),
    {
      label: t('workspace.lastActive'),
      value: `${relativeTime(ws.last_active_at, locale.value, now.value)} (${dateTime(ws.last_active_at, locale.value)})`,
    },
    ...(ws.started_at
      ? [
          ws.desired === 'running' && uptimeSeconds != null
            ? {
                label: t('workspace.uptime'),
                value: `${duration(uptimeSeconds, locale.value)} (${dateTime(ws.started_at, locale.value)})`,
              }
            : {
                label: t('workspace.lastStarted'),
                value: dateTime(ws.started_at, locale.value),
              },
        ]
      : []),
    { label: t('workspace.template'), value: templateValue },
    { label: t('workspace.autoUpgrade'), value: t(ws.auto_upgrade ? 'form.on' : 'form.off') },
    { label: t('workspace.image'), value: ws.image, mono: true },
    ...(ws.sidecar_outdated
      ? [{ label: t('workspace.sidecar'), value: t('workspace.sidecarOutdated') }]
      : []),
    ...((locations.value?.length ?? 0) > 1 ||
    ws.startup_diagnostic ||
    ws.status_code ||
    !ws.worker.online
      ? [{ label: t('workspace.worker'), value: ws.worker.title || ws.worker.name }]
      : []),
    {
      label: t('team.label'),
      value: ws.personal ? t('team.personalOf', { name: ws.team_name }) : ws.team_name,
    },
    { label: t('workspace.creator'), value: ws.creator_name || '—' },
    { label: t('common.created'), value: dateTime(ws.created_at, locale.value) },
  ]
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
  const proxy = `idkctl ssh --stdio ${url}`
  return [`Host idekube-${ws.id}`, '  User idekube', `  ProxyCommand ${proxy}`].join('\n')
})

const managed = computed(() => (workspace.value ? managedNote(workspace.value) : undefined))
const canAccess = computed(() => !!workspace.value && mayAccess(workspace.value))
const canMaintain = computed(() => !!workspace.value && mayMaintain(workspace.value))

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
      :body="diagnosticText(error)"
    >
      <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
    </State>
    <div v-else-if="workspace" class="space-y-7">
      <section class="space-y-3">
        <div class="flex flex-wrap items-center gap-2">
          <PhaseBadge :phase="workspace.phase" />
          <span class="flex-1" />
          <Button
            v-if="classifyWorkspace(workspace).canOpen && canAccess"
            size="sm"
            @click="open(workspace)"
          >
            <ExternalLink />{{ t('workspace.open') }}
          </Button>
          <template v-if="canMaintain && !classifyWorkspace(workspace).isDeleting">
            <template v-if="classifyWorkspace(workspace).canStop">
              <Button
                variant="outline"
                size="sm"
                :disabled="!!managed || isPending(workspace.id)"
                :loading="isPending(workspace.id, 'restart')"
                @click="restart.mutate(workspace)"
              >
                <RotateCw />{{ t('workspace.restart') }}
              </Button>
              <Button
                variant="outline"
                size="sm"
                :disabled="!!managed || isPending(workspace.id)"
                :loading="isPending(workspace.id, 'stop')"
                @click="stop.mutate(workspace)"
              >
                <CircleStop />{{ t('workspace.stop') }}
              </Button>
            </template>
            <Button
              v-else-if="classifyWorkspace(workspace).canStart"
              variant="outline"
              size="sm"
              :disabled="!!managed || isPending(workspace.id)"
              :loading="isPending(workspace.id, 'start')"
              @click="start.mutate(workspace)"
            >
              <Play />{{ t('workspace.start') }}
            </Button>
          </template>
          <IconButton
            v-if="canAccess && classifyWorkspace(workspace).canEdit"
            :as="RouterLink"
            :to="{ name: 'workspace-edit', params: { id: workspace.id } }"
            :label="t('common.edit')"
            :blocked="managed"
            ><Pencil
          /></IconButton>
          <IconButton
            v-if="canMaintain && classifyWorkspace(workspace).canDelete"
            :label="t('common.delete')"
            :blocked="managed"
            @click="remove"
            ><Trash2
          /></IconButton>
        </div>
        <p v-if="workspace.description" class="text-muted-foreground whitespace-pre-line">
          {{ workspace.description }}
        </p>
        <p v-if="managed" class="bg-muted/50 rounded-lg p-3">{{ managed }}</p>
        <StatusNote :resource="workspace" block />
        <p v-if="!workspace.worker.online" class="bg-warning/10 text-warning rounded-lg p-3">
          {{ t('workspace.workerOffline') }}
        </p>
        <div
          v-if="hasCountdown"
          class="space-y-1.5 rounded-lg border p-3 text-sm tabular-nums"
          :class="
            countdownUrgent
              ? 'border-warning/30 bg-warning/10 text-warning'
              : 'border-border bg-muted/50'
          "
        >
          <p v-if="workspace.idle_stop_at" class="flex items-start gap-2">
            <Clock class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>
              <span class="font-medium">
                {{
                  workspace.idle_stop_reason === 'disconnected'
                    ? t('workspace.disconnectCountdown', {
                        remaining: formatRemaining(idleRemainingS),
                      })
                    : t('workspace.idleCountdown', {
                        remaining: formatRemaining(idleRemainingS),
                      })
                }}
              </span>
              <span class="opacity-80"> · {{ dateTime(workspace.idle_stop_at, locale) }}</span>
            </span>
          </p>
          <p v-if="workspace.max_runtime_stop_at" class="flex items-start gap-2">
            <Clock class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>
              <span class="font-medium">
                {{
                  t('workspace.maxRuntimeCountdown', {
                    remaining: formatRemaining(maxRuntimeRemainingS),
                  })
                }}
              </span>
              <span class="opacity-80">
                · {{ dateTime(workspace.max_runtime_stop_at, locale) }}</span
              >
            </span>
          </p>
        </div>
      </section>

      <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2.5">
        <template v-for="fact in facts" :key="fact.label">
          <dt class="text-muted-foreground">{{ fact.label }}</dt>
          <dd class="min-w-0 break-words" :class="fact.mono && 'font-mono text-xs'">
            {{ fact.value }}
          </dd>
        </template>
      </dl>

      <section v-if="canAccess" class="space-y-2.5">
        <h3 class="font-semibold">{{ t('workspace.connect') }}</h3>
        <div v-if="!workspace.url" class="space-y-2">
          <p class="text-muted-foreground">{{ t('workspace.noDomain') }}</p>
          <Button
            v-if="can('worker:read') && workspace.worker.id"
            variant="outline"
            size="sm"
            :as="RouterLink"
            :to="{ name: 'worker', params: { id: workspace.worker.id } }"
          >
            {{ t('workspace.manageWorkers') }}
          </Button>
        </div>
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
        <div class="flex items-center justify-between gap-2">
          <h3 class="font-semibold">{{ t('nav.volumes') }}</h3>
          <Button
            v-if="!managed && canAccess && classifyWorkspace(workspace).canEdit"
            variant="ghost"
            size="sm"
            :as="RouterLink"
            :to="{ name: 'workspace-edit', params: { id: workspace.id } }"
            >{{ t('volume.editMounts') }}</Button
          >
        </div>
        <QueryFailure
          v-if="mountsError"
          :title="t('workspace.mountsFailed')"
          :error="mountsError"
          @retry="retryMounts()"
        />
        <p v-else-if="!volumes" role="status" class="text-muted-foreground">
          {{ t('common.loading') }}
        </p>
        <ul v-else class="border-border divide-border divide-y rounded-lg border">
          <li
            v-for="mount in attached"
            :key="mount.mount_path"
            class="flex items-center gap-3 px-3 py-2"
          >
            <div class="min-w-0 flex-1">
              <p class="flex items-center gap-2 font-medium">
                <span class="truncate">{{ mount.volume.name }}</span>
                <Badge v-if="mount.volume.auto_delete" variant="muted">{{
                  t('volume.home')
                }}</Badge>
                <PhaseBadge v-if="mount.volume.phase !== 'ready'" :phase="mount.volume.phase" />
                <Badge v-if="mount.read_only" variant="muted">{{ t('volume.readOnly') }}</Badge>
              </p>
              <p class="text-muted-foreground truncate font-mono text-xs">{{ mount.mount_path }}</p>
              <p v-if="mount.sub_path" class="text-muted-foreground truncate font-mono text-xs">
                {{ t('volume.subPathValue', { path: mount.sub_path }) }}
              </p>
              <p
                v-if="mount.volume.external_claim"
                class="text-muted-foreground font-mono text-xs break-words"
              >
                PVC {{ mount.volume.external_claim }}
              </p>
              <StatusNote :resource="mount.volume" block class="mt-1 text-xs" />
            </div>
            <span class="text-muted-foreground whitespace-nowrap tabular-nums">{{
              size(mount.volume.size_mb, locale)
            }}</span>
          </li>
          <li v-if="incomplete" class="text-warning space-y-2 p-3" role="alert">
            <p>
              {{
                t('workspace.incompleteMounts', {
                  visible: attached.length,
                  total: workspace.mount_count,
                })
              }}
            </p>
            <Button
              variant="outline"
              size="sm"
              @click="reloadMounts"
              >{{ t('common.retry') }}</Button
            >
          </li>
          <li v-else-if="attached.length === 0" class="text-muted-foreground px-3 py-3">
            {{ t('volume.noneAttached') }}
          </li>
        </ul>
      </section>

      <template v-if="canAccess && workspace.phase === 'running' && workspace.url">
        <p v-if="insecure(workspace.url)" class="text-muted-foreground">
          {{ t('files.insecure') }}
        </p>
        <template v-else>
          <WorkspaceTasks :workspace="workspace.id" />
          <WorkspaceFiles :workspace="workspace.id" />
        </template>
      </template>

      <VariablesSection
        v-if="canAccess"
        :workspace="workspace.id"
        :title="t('variables.workspaceTitle')"
        :hint="t('variables.workspaceHint')"
        :locked="!!managed"
      />

      <ModuleSlot
        name="workspace.detail"
        :workspace="workspace"
        :mounts="writableMounts"
        :locked="!!managed || !canAccess"
        :include-plugins="canAccess"
      />
    </div>
  </Modal>
</template>
