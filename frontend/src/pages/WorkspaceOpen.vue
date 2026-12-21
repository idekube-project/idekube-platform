<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, CircleStop, LoaderCircle, Play, RotateCw } from 'lucide-vue-next'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import StatusNote from '@/components/StatusNote.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { useWorkspaceAccess } from '@/composables/team'
import { requestedPath, stopReasonText, useWorkspaceActions } from '@/composables/workspaceActions'
import { diagnosticText } from '@/i18n/errors'

const { t } = useI18n()
const route = useRoute()
const id = computed(() => String(route.params.id ?? ''))
const targetPath = computed(() => requestedPath(route.query.rd))

const { canMaintain } = useWorkspaceAccess()
const { start, restart, isPending, managedNote } = useWorkspaceActions()

type OpenSessionState =
  | { status: 'idle' }
  | { status: 'awaiting_start' }
  | { status: 'opening' }
  | { status: 'error'; error: unknown }

const openState = ref<OpenSessionState>({ status: 'idle' })
let openAbort: AbortController | null = null

function abortOpen() {
  openAbort?.abort()
  openAbort = null
}

onBeforeUnmount(abortOpen)

const {
  data: workspace,
  error: wsError,
  refetch,
} = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({
    params: { path: { workspace_id: id.value } },
  })),
  enabled: () => !!id.value,
  retry: false,
  refetchInterval: ({ state }) => {
    const phase = state.data?.phase
    if (!phase) return false
    if (phase === 'starting' || phase === 'pending' || phase === 'stopping') return 2_000
    if (openState.value.status === 'awaiting_start' && phase !== 'running') return 2_000
    return false
  },
})

const phase = computed(() => workspace.value?.phase ?? '')
const stopReason = computed(() => stopReasonText(workspace.value?.stop_reason))
const managed = computed(() => (workspace.value ? managedNote(workspace.value) : undefined))
const mayMaintain = computed(() => !!workspace.value && canMaintain(workspace.value))
const detailRoute = computed(() => ({ name: 'workspaces', query: { ws: id.value } }))

async function openSession() {
  const targetId = id.value
  if (!targetId || openState.value.status === 'opening') return
  abortOpen()
  const controller = new AbortController()
  openAbort = controller
  openState.value = { status: 'opening' }
  try {
    const { url } = await unwrap(
      api.POST('/v1/workspaces/{workspace_id}/session', {
        params: { path: { workspace_id: targetId } },
        body: { path: targetPath.value },
        signal: controller.signal,
      }),
    )
    if (controller.signal.aborted || id.value !== targetId) return
    location.replace(url)
  } catch (reason) {
    if (controller.signal.aborted || id.value !== targetId) return
    openState.value = { status: 'error', error: reason }
  } finally {
    if (openAbort === controller) openAbort = null
  }
}

watch(id, () => {
  abortOpen()
  openState.value = { status: 'idle' }
})

watch(
  [() => workspace.value?.phase, () => workspace.value?.url],
  ([nextPhase, url]) => {
    if (nextPhase === 'running') {
      if (
        url &&
        (openState.value.status === 'idle' || openState.value.status === 'awaiting_start')
      ) {
        void openSession()
      } else if (!url) {
        abortOpen()
        openState.value = { status: 'idle' }
      }
    } else if (nextPhase === 'failed' || nextPhase === 'unreachable' || nextPhase === 'deleting') {
      abortOpen()
      openState.value = { status: 'idle' }
    } else if (nextPhase && openState.value.status !== 'awaiting_start') {
      abortOpen()
      openState.value = { status: 'idle' }
    }
  },
  { immediate: true },
)

async function startAndOpen() {
  if (!workspace.value) return
  abortOpen()
  openState.value = { status: 'idle' }
  try {
    await start.mutateAsync(workspace.value)
    openState.value = { status: 'awaiting_start' }
    await refetch()
  } catch {
    openState.value = { status: 'idle' }
  }
}

async function restartAndOpen() {
  if (!workspace.value) return
  abortOpen()
  openState.value = { status: 'idle' }
  try {
    await restart.mutateAsync(workspace.value)
    openState.value = { status: 'awaiting_start' }
    await refetch()
  } catch {
    openState.value = { status: 'idle' }
  }
}
</script>

<template>
  <div class="flex min-h-dvh items-center justify-center p-6">
    <State
      v-if="wsError"
      :icon="CircleAlert"
      tone="danger"
      :title="t('workspace.openFailed')"
      :body="diagnosticText(wsError)"
    >
      <div class="flex flex-wrap justify-center gap-2">
        <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
        <Button variant="outline" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </State>

    <State
      v-else-if="openState.status === 'error'"
      :icon="CircleAlert"
      tone="danger"
      :title="t('workspace.openFailed')"
      :body="diagnosticText(openState.error)"
    >
      <div class="flex flex-wrap justify-center gap-2">
        <Button @click="openSession()">{{ t('common.retry') }}</Button>
        <Button variant="outline" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </State>

    <p
      v-else-if="!workspace || (phase === 'running' && workspace.url)"
      class="text-muted-foreground flex items-center gap-2"
      role="status"
    >
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('workspace.opening') }}
    </p>

    <State
      v-else-if="phase === 'running' && !workspace.url"
      :icon="CircleAlert"
      tone="danger"
      :title="workspace.name"
      :body="t('workspace.noDomain')"
    >
      <div class="flex flex-wrap justify-center gap-2">
        <Button variant="outline" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </State>

    <div
      v-else-if="phase === 'starting' || phase === 'pending' || phase === 'stopping'"
      class="border-border bg-card w-full max-w-md space-y-4 rounded-xl border p-6 text-center"
      role="status"
    >
      <div class="flex flex-col items-center gap-2">
        <LoaderCircle class="text-primary size-6 animate-spin" aria-hidden="true" />
        <h1 class="text-lg font-semibold">{{ workspace.name }}</h1>
        <PhaseBadge :phase="workspace.phase" />
      </div>
      <p class="text-muted-foreground text-sm">
        {{ t(phase === 'stopping' ? 'workspace.openStopping' : 'workspace.openStarting') }}
      </p>
      <StatusNote :resource="workspace" block class="text-left text-sm" />
      <div class="flex flex-wrap justify-center gap-2 pt-1">
        <Button variant="outline" size="sm" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" size="sm" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </div>

    <div
      v-else-if="phase === 'stopped'"
      class="border-border bg-card w-full max-w-md space-y-4 rounded-xl border p-6 text-center"
    >
      <div class="flex flex-col items-center gap-2">
        <CircleStop class="text-muted-foreground size-6" aria-hidden="true" />
        <h1 class="text-lg font-semibold">{{ workspace.name }}</h1>
        <PhaseBadge :phase="workspace.phase" />
      </div>
      <p v-if="!stopReason" class="text-muted-foreground text-sm">
        {{ t('workspace.openStoppedBody') }}
      </p>
      <StatusNote :resource="workspace" block class="text-left text-sm" />
      <p v-if="managed" class="bg-muted/50 rounded-lg p-3 text-left text-sm">{{ managed }}</p>
      <div class="flex flex-wrap justify-center gap-2 pt-1">
        <Button
          v-if="mayMaintain && !managed"
          :loading="isPending(workspace.id, 'start')"
          :disabled="isPending(workspace.id)"
          @click="startAndOpen"
        >
          <Play />{{ t('workspace.startAndOpen') }}
        </Button>
        <Button variant="outline" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </div>

    <div
      v-else
      class="border-border bg-card w-full max-w-md space-y-4 rounded-xl border p-6 text-center"
    >
      <div class="flex flex-col items-center gap-2">
        <CircleAlert class="text-destructive size-6" aria-hidden="true" />
        <h1 class="text-lg font-semibold">{{ workspace.name }}</h1>
        <PhaseBadge :phase="workspace.phase" />
      </div>
      <StatusNote :resource="workspace" block class="text-left text-sm" />
      <p v-if="stopReason" class="text-muted-foreground text-sm">
        {{ stopReason }}
      </p>
      <p v-if="managed" class="bg-muted/50 rounded-lg p-3 text-left text-sm">{{ managed }}</p>
      <div class="flex flex-wrap justify-center gap-2 pt-1">
        <Button
          v-if="phase !== 'deleting' && mayMaintain && !managed && workspace.desired === 'running'"
          :loading="isPending(workspace.id, 'restart')"
          :disabled="isPending(workspace.id)"
          @click="restartAndOpen"
        >
          <RotateCw />{{ t('workspace.restart') }}
        </Button>
        <Button
          v-else-if="
            phase !== 'deleting' && mayMaintain && !managed && workspace.desired === 'stopped'
          "
          :loading="isPending(workspace.id, 'start')"
          :disabled="isPending(workspace.id)"
          @click="startAndOpen"
        >
          <Play />{{ t('workspace.startAndOpen') }}
        </Button>
        <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
        <Button variant="outline" :as="RouterLink" :to="detailRoute">
          {{ t('workspace.viewDetails') }}
        </Button>
        <Button variant="ghost" :as="RouterLink" :to="{ name: 'workspaces' }">
          {{ t('workspace.backToList') }}
        </Button>
      </div>
    </div>
  </div>
</template>
