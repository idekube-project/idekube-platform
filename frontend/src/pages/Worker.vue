<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import {
  ArrowLeft,
  Ban,
  ChevronRight,
  CircleAlert,
  KeyRound,
  LogOut,
  Play,
  ShieldCheck,
  Terminal,
  Trash2,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import AgentItem from '@/components/AgentItem.vue'
import FormSection from '@/components/FormSection.vue'
import NetworkCheck from '@/components/NetworkCheck.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import Meter from '@/components/common/Meter.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { useSettingsText } from '@/components/settings/text'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { relativeTime, size } from '@/lib/format'
import { clone, type JsonSchema } from '@/lib/schemaForm'
import { setWorkerTokenHandoff, summarizeInstallConfig } from '@/lib/workerInstall'
import { classifyWorker, withWorkerCapacity, workerStatus } from '@/lib/workers'

const { t, locale } = useI18n()
const cores = (m: number) => t('worker.cores', { n: Math.round(m / 100) / 10 })
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const id = computed(() => route.params.id as string)
const manage = computed(() => can('worker:manage'))

const {
  data: worker,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/workers/{worker_id}', () => ({ params: { path: { worker_id: id.value } } })),
  select: withWorkerCapacity,
  refetchInterval: ({ state }) => (state.data?.state === 'draining' ? 3_000 : 15_000),
})
const { data: defaults } = useQuery({
  ...apiQuery('/v1/workers/settings'),
})
const { data: meta } = useQuery(metaQuery)
const { data: logs } = useQuery({
  ...apiQuery('/v1/workers/{worker_id}/logs', () => ({
    params: { path: { worker_id: id.value }, query: { limit: 200 } },
  })),
  refetchInterval: 15_000,
})

const connected = computed(() => worker.value?.agents.filter((a) => a.connected) ?? [])
const gone = computed(() => worker.value?.agents.filter((a) => !a.connected) ?? [])
const deploymentSummary = computed(() =>
  worker.value ? summarizeInstallConfig(worker.value) : null,
)

const loadedWorkerId = ref('')
const titleDraft = ref('')
const titleBaseline = ref('')
const scheduling = ref({ state: 'active', weight: 1 as number | null })
const schedulingBaseline = ref({ state: 'active', weight: 1 as number | null })
const overrides = ref<Record<string, unknown>>({})
const overridesBaseline = ref('{}')
let bypassingGuard = false

const titleDirty = computed(() => titleDraft.value.trim() !== titleBaseline.value)
const schedulingDirty = computed(
  () =>
    scheduling.value.state !== schedulingBaseline.value.state ||
    scheduling.value.weight !== schedulingBaseline.value.weight,
)
const overridesDirty = computed(() => JSON.stringify(overrides.value) !== overridesBaseline.value)
const anyDirty = computed(() => titleDirty.value || schedulingDirty.value || overridesDirty.value)

onBeforeRouteLeave(
  () =>
    bypassingGuard ||
    !anyDirty.value ||
    confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    }),
)
useEventListener(
  window,
  'beforeunload',
  (event) => anyDirty.value && !bypassingGuard && event.preventDefault(),
)

watch(
  worker,
  (next) => {
    if (!next) return
    const switched = loadedWorkerId.value !== next.id
    if (switched) {
      loadedWorkerId.value = next.id
      titleDraft.value = next.title
      titleBaseline.value = next.title
      scheduling.value = { state: next.state, weight: next.weight }
      schedulingBaseline.value = { state: next.state, weight: next.weight }
      overrides.value = clone(next.overrides)
      overridesBaseline.value = JSON.stringify(overrides.value)
      return
    }
    if (!titleDirty.value) {
      titleDraft.value = next.title
      titleBaseline.value = next.title
    }
    if (!schedulingDirty.value) {
      scheduling.value = { state: next.state, weight: next.weight }
      schedulingBaseline.value = { state: next.state, weight: next.weight }
    }
    if (!overridesDirty.value) {
      overrides.value = clone(next.overrides)
      overridesBaseline.value = JSON.stringify(overrides.value)
    }
  },
  { immediate: true },
)

const updateTitle = useAction(
  (title: string) =>
    unwrap(
      api.PATCH('/v1/workers/{worker_id}', {
        params: { path: { worker_id: id.value } },
        body: { title },
      }),
    ),
  { invalidate: ['workers'], success: () => t('worker.saved') },
)

function saveTitle() {
  const nextTitle = titleDraft.value.trim()
  updateTitle.mutate(nextTitle, {
    onSuccess: () => {
      titleDraft.value = nextTitle
      titleBaseline.value = nextTitle
    },
  })
}

function discardTitle() {
  titleDraft.value = titleBaseline.value
}

const updateScheduling = useAction(
  (body: { state?: 'active' | 'cordoned' | 'maintenance'; weight: number | null }) =>
    unwrap(
      api.PATCH('/v1/workers/{worker_id}', { params: { path: { worker_id: id.value } }, body }),
    ),
  { invalidate: ['workers'], success: () => t('worker.saved') },
)

function saveScheduling() {
  const body: { state?: 'active' | 'cordoned' | 'maintenance'; weight: number | null } = {
    weight: scheduling.value.weight,
  }
  if (
    worker.value?.state !== 'maintenance' &&
    (scheduling.value.state === 'active' ||
      scheduling.value.state === 'cordoned' ||
      scheduling.value.state === 'maintenance')
  ) {
    body.state = scheduling.value.state
  }
  updateScheduling.mutate(body, {
    onSuccess: (updated) => {
      scheduling.value = { state: updated.state, weight: updated.weight }
      schedulingBaseline.value = { state: updated.state, weight: updated.weight }
    },
  })
}

function discardScheduling() {
  scheduling.value = { ...schedulingBaseline.value }
}

const updateOverrides = useAction(
  (nextOverrides: Record<string, unknown>) =>
    unwrap(
      api.PATCH('/v1/workers/{worker_id}', {
        params: { path: { worker_id: id.value } },
        body: { overrides: nextOverrides },
      }),
    ),
  { invalidate: ['workers'], success: () => t('worker.saved') },
)

function saveOverrides() {
  const snapshot = clone(overrides.value)
  updateOverrides.mutate(snapshot, {
    onSuccess: (updated) => {
      overrides.value = clone(updated.overrides)
      overridesBaseline.value = JSON.stringify(overrides.value)
    },
  })
}

function discardOverrides() {
  overrides.value = clone(worker.value?.overrides ?? {})
  overridesBaseline.value = JSON.stringify(overrides.value)
}

function resetOverride(key: string) {
  const next = { ...overrides.value }
  delete next[key]
  overrides.value = next
}

const fieldText = useSettingsText().fieldText(() => 'worker')

const rotate = useAction(
  (revoke: boolean) =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/token', {
        params: { path: { worker_id: id.value }, query: { revoke } },
      }),
    ),
  { invalidate: ['workers'], success: () => t('worker.rotated') },
)

async function rotateToken(revoke: boolean) {
  if (anyDirty.value) {
    const discard = await confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    })
    if (!discard) return
  }
  const action = revoke ? t('worker.revoke') : t('worker.rotate')
  const ok = await confirm({
    title: action,
    body: revoke ? t('worker.revokeConfirm') : t('worker.rotateConfirm'),
    action,
  })
  if (!ok || !worker.value) return
  const targetId = worker.value.id
  rotate.mutate(revoke, {
    onSuccess: (rotated) => {
      setWorkerTokenHandoff({
        workerId: targetId,
        token: rotated.token,
        artifacts: rotated.artifacts,
      })
      bypassingGuard = true
      void router.push({ name: 'worker-install', params: { id: targetId } })
    },
  })
}

const rotateCaAction = useAction(
  () =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/rotate-ca', {
        params: { path: { worker_id: id.value } },
      }),
    ),
  { invalidate: ['workers'] },
)

async function rotateSidecarCa() {
  const ok = await confirm({
    title: t('worker.rotateCa'),
    body: t('worker.rotateCaConfirm'),
    action: t('worker.rotateCa'),
  })
  if (!ok) return
  rotateCaAction.mutate(undefined, {
    onSuccess: (res) => {
      toast.success(t('worker.caRotated', { count: res.workspaces }))
    },
  })
}

type ResumeState = 'active' | 'cordoned'
type WorkerModal =
  { kind: 'none' } | { kind: 'resume'; target: ResumeState } | { kind: 'remove'; force: boolean }

const modal = ref<WorkerModal>({ kind: 'none' })
const resume = useAction(
  (state: ResumeState) =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/resume', {
        params: { path: { worker_id: id.value } },
        body: { state },
      }),
    ),
  {
    invalidate: ['workers'],
    success: (state) => (state === 'cordoned' ? t('worker.resumedCordoned') : t('worker.resumed')),
    done: () => {
      modal.value = { kind: 'none' }
    },
  },
)
const workerView = computed(() => (worker.value ? classifyWorker(worker.value) : null))
const held = computed(() => workerView.value?.held ?? false)
const draining = computed(() => workerView.value?.draining ?? false)
const canDrain = computed(() => workerView.value?.canDrain ?? false)
function openResume(target: ResumeState) {
  if (!workerView.value?.canResume) return
  modal.value = { kind: 'resume', target }
}
function openRemove() {
  modal.value = { kind: 'remove', force: false }
}
function closeModal() {
  modal.value = { kind: 'none' }
}
function onStateSelect(next: string) {
  if (worker.value?.state === 'maintenance') {
    if (next === 'active' || next === 'cordoned') {
      openResume(next)
    }
    return
  }
  scheduling.value.state = next
}
const drainAction = useAction(
  () =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/drain', { params: { path: { worker_id: id.value } } }),
    ),
  { invalidate: ['workers', 'workspaces', 'volumes'], success: () => t('worker.drainStarted') },
)
async function drainWorker() {
  const ok = await confirm({
    title: t('worker.drainTitle', { name: worker.value?.title || worker.value?.name }),
    body: t('worker.drainBody', {
      running: worker.value?.running ?? 0,
      volumes: worker.value?.volumes ?? 0,
    }),
    action: t('worker.drain'),
  })
  if (ok) drainAction.mutate()
}

// What was deleted and waits for the worker's cluster to remove it; once
// the worker is silent, it may be forgotten one at a time.
const { data: waiting } = useQuery({
  ...apiQuery('/v1/workers/{worker_id}/removing', () => ({
    params: { path: { worker_id: id.value } },
  })),
  refetchInterval: 15_000,
})
const silent = computed(
  () =>
    !worker.value?.seen_at || Date.now() - new Date(worker.value.seen_at).getTime() > 5 * 60_000,
)
type Held = NonNullable<typeof waiting.value>[number]
const forget = useAction(
  (held: Held) =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/forget', {
        params: { path: { worker_id: id.value } },
        body: { kind: held.kind, id: held.id },
      }),
    ),
  { invalidate: ['workers', 'workspaces', 'volumes'], success: () => t('worker.forgotten') },
)
async function confirmForget(held: Held) {
  const ok = await confirm({
    title: t('worker.forgetTitle', { name: held.name }),
    body: t('worker.forgetBody'),
    action: t('worker.forget'),
  })
  if (ok) forget.mutate(held)
}

const inUse = computed(() => (worker.value?.workspaces ?? 0) + (worker.value?.volumes ?? 0) > 0)
const remove = useAction(
  (forceDelete: boolean) =>
    unwrap(
      api.DELETE('/v1/workers/{worker_id}', {
        params: { path: { worker_id: id.value }, query: { force: forceDelete } },
      }),
    ),
  {
    invalidate: ['workers'],
    success: () => t('worker.removed'),
    done: () => {
      modal.value = { kind: 'none' }
      bypassingGuard = true
      void router.push({ name: 'workers' })
    },
  },
)
</script>

<template>
  <div>
    <RouterLink
      :to="{ name: 'workers' }"
      class="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5"
    >
      <ArrowLeft class="size-4" aria-hidden="true" />{{ t('nav.workers') }}
    </RouterLink>
    <div v-if="worker" class="mt-2 flex flex-wrap items-center gap-3">
      <h2 class="truncate text-xl font-semibold">{{ worker.title || worker.name }}</h2>
      <Badge :variant="workerStatus(worker).tone">{{
        t(`worker.${workerStatus(worker).key}`)
      }}</Badge>
      <Badge v-if="!worker.seen_at" variant="warning">{{ t('worker.neverConnected') }}</Badge>
    </div>
  </div>

  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  >
    <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
  </State>
  <div
    v-else-if="worker"
    class="mt-5 grid grid-cols-[minmax(0,1fr)] items-start gap-5 lg:grid-cols-[minmax(0,42rem)_20rem]"
  >
    <div class="space-y-5">
      <section
        v-if="!worker.seen_at"
        class="border-info/40 bg-info/10 flex flex-wrap items-start justify-between gap-3 rounded-xl border p-4"
        role="status"
      >
        <div class="min-w-0 flex-1 space-y-1">
          <h3 class="font-semibold">{{ t('worker.onboardingTitle') }}</h3>
          <p class="text-muted-foreground text-sm">{{ t('worker.onboardingBody') }}</p>
        </div>
        <Button
          v-if="manage"
          :as="RouterLink"
          :to="{ name: 'worker-install', params: { id: worker.id } }"
        >
          <Terminal aria-hidden="true" />{{ t('worker.onboardingAction') }}
        </Button>
      </section>

      <section
        v-if="draining"
        class="border-warning/40 bg-warning/10 flex flex-wrap items-start gap-3 rounded-xl border p-4"
        role="status"
      >
        <div class="min-w-0 flex-1 space-y-1">
          <h3 class="font-semibold">{{ t('worker.draining') }}</h3>
          <p>
            {{
              worker.drain?.phase === 'archiving'
                ? t('worker.drainArchiving', { remaining: worker.drain.volumes_remaining })
                : t('worker.drainEvicting', { remaining: worker.drain?.workspaces_remaining ?? 0 })
            }}
          </p>
          <p class="text-muted-foreground text-xs">{{ t('worker.drainProgressHint') }}</p>
        </div>
      </section>
      <section
        v-else-if="held"
        class="border-warning/40 bg-warning/10 flex flex-wrap items-start gap-3 rounded-xl border p-4"
        role="status"
      >
        <div class="min-w-0 flex-1 space-y-1">
          <h3 class="font-semibold">{{ t('worker.maintenance') }}</h3>
          <p>{{ t('worker.maintenanceHint') }}</p>
          <p class="text-muted-foreground">
            {{
              worker.maintenance_reason ||
              worker.agents.find((a) => a.connected && a.maintenance)?.maintenance ||
              t('worker.maintenanceByHand')
            }}
          </p>
          <p v-if="worker.drain?.phase === 'done'" class="text-foreground text-xs font-medium">
            {{ t('worker.drainDone') }}
          </p>
          <p v-else-if="worker.drain?.phase === 'failed'" class="text-destructive text-xs">
            {{ t('worker.drainFailed', { error: worker.drain.error }) }}
          </p>
        </div>
        <div v-if="manage" class="flex flex-wrap gap-2">
          <Button
            variant="outline"
            :disabled="!canDrain"
            :loading="drainAction.isPending.value"
            :title="!canDrain ? t('worker.drainDisabledHint') : undefined"
            @click="drainWorker"
          >
            <LogOut aria-hidden="true" />{{ t('worker.drain') }}
          </Button>
          <Button
            variant="outline"
            :loading="resume.isPending.value && resume.variables.value === 'cordoned'"
            @click="openResume('cordoned')"
          >
            <Ban aria-hidden="true" />{{ t('worker.resumeCordoned') }}
          </Button>
          <Button
            variant="outline"
            :loading="resume.isPending.value && resume.variables.value === 'active'"
            @click="openResume('active')"
          >
            <Play aria-hidden="true" />{{ t('worker.resumeActive') }}
          </Button>
        </div>
      </section>
      <section
        v-if="worker.shortfall"
        class="border-warning/40 bg-warning/10 space-y-1 rounded-xl border p-4"
        role="status"
      >
        <h3 class="font-semibold">{{ t('worker.short') }}</h3>
        <p>{{ t('worker.shortHint') }}</p>
        <p class="text-muted-foreground">{{ worker.shortfall }}</p>
      </section>
      <section
        v-for="stranger in worker.strangers"
        :key="stranger.worker_id"
        class="border-warning/40 bg-warning/10 space-y-1 rounded-xl border p-4"
        role="status"
      >
        <h3 class="font-semibold">{{ t('worker.strangers', { count: stranger.objects }) }}</h3>
        <p>
          {{
            stranger.worker_id === worker.id
              ? t('worker.strangersRelease')
              : stranger.name
                ? t('worker.strangersOf', { name: stranger.name })
                : t('worker.strangersUnknown', { id: stranger.worker_id })
          }}
        </p>
      </section>
      <FormSection
        v-if="waiting?.length"
        :title="t('worker.waiting')"
        :hint="silent ? t('worker.waitingSilent') : t('worker.waitingHint')"
      >
        <ul class="divide-border divide-y">
          <li
            v-for="item in waiting"
            :key="`${item.kind}:${item.id}`"
            class="flex items-center justify-between gap-3 py-2"
          >
            <span class="min-w-0 truncate">
              {{ item.name }}
              <span class="text-muted-foreground"
                >· {{ t(`worker.kind.${item.kind}`) }} · {{ item.id }}</span
              >
            </span>
            <Button
              v-if="manage && silent"
              variant="outline"
              size="sm"
              @click="confirmForget(item)"
            >
              {{ t('worker.forget') }}
            </Button>
          </li>
        </ul>
      </FormSection>
      <FormSection :title="t('worker.overview')">
        <form v-if="manage" class="flex flex-wrap items-end gap-2" @submit.prevent="saveTitle">
          <FormField :label="t('worker.title')" class="min-w-48 flex-1">
            <Input v-model="titleDraft" maxlength="128" :placeholder="worker.name" />
          </FormField>
          <Button v-if="titleDirty" type="button" variant="ghost" size="sm" @click="discardTitle">
            {{ t('worker.discard') }}
          </Button>
          <Button
            variant="outline"
            type="submit"
            :disabled="!titleDirty"
            :loading="updateTitle.isPending.value"
          >
            {{ t('common.save') }}
          </Button>
        </form>
        <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
          <dt class="text-muted-foreground">{{ t('worker.name') }}</dt>
          <dd class="font-mono text-xs leading-5">{{ worker.name }}</dd>
          <dt class="text-muted-foreground">{{ t('worker.domain') }}</dt>
          <dd class="font-mono text-xs leading-5">
            {{
              worker.domain
                ? `${worker.scheme}://*.${worker.domain}`
                : deploymentSummary?.domain
                  ? `${deploymentSummary.scheme}://*.${deploymentSummary.domain}`
                  : t('worker.noDomain')
            }}
          </dd>
          <dt class="text-muted-foreground">{{ t('worker.version') }}</dt>
          <dd class="font-mono text-xs leading-5">{{ worker.agent_version || '—' }}</dd>
          <dt class="text-muted-foreground">{{ t('worker.lastSeen') }}</dt>
          <dd>{{ worker.seen_at ? relativeTime(worker.seen_at, locale) : t('worker.never') }}</dd>
          <dt class="text-muted-foreground">{{ t('worker.workspaces') }}</dt>
          <dd>
            {{ t('worker.runningOf', { running: worker.running, total: worker.workspaces }) }}
          </dd>
          <dt class="text-muted-foreground">{{ t('worker.volumes') }}</dt>
          <dd class="tabular-nums">
            {{ worker.volumes }}
            <span v-if="worker.allocated.storage_mb" class="text-muted-foreground">
              · {{ size(worker.allocated.storage_mb, locale) }}
            </span>
          </dd>
          <template
            v-if="
              worker.capacity.cpu_m ||
              worker.capacity.memory_mb ||
              worker.capacity.storage_mb ||
              worker.capacity.capped
            "
          >
            <dt class="text-muted-foreground">{{ t('worker.capacity') }}</dt>
            <dd class="space-y-0.5 tabular-nums">
              <div class="flex flex-wrap items-center gap-2">
                <span>
                  {{
                    [
                      worker.capacity.cpu_m ? cores(worker.capacity.cpu_m) : '',
                      worker.capacity.memory_mb ? size(worker.capacity.memory_mb, locale) : '',
                      worker.capacity.storage_mb ? size(worker.capacity.storage_mb, locale) : '',
                    ]
                      .filter(Boolean)
                      .join(' · ') || '—'
                  }}
                </span>
                <Badge v-if="worker.capacity.capped" variant="secondary">
                  {{ t('worker.capped') }}
                </Badge>
              </div>
              <p
                v-if="worker.capacity.capped && worker.inventory.cpu_m"
                class="text-muted-foreground text-xs"
              >
                {{
                  t('worker.clusterReported', {
                    cpu: cores(worker.inventory.cpu_m),
                    memory: size(worker.inventory.memory_mb, locale),
                  })
                }}
              </p>
            </dd>
          </template>
          <template
            v-if="
              worker.allocatable.cpu_m ||
              worker.allocatable.memory_mb ||
              worker.allocatable.storage_mb
            "
          >
            <dt class="text-muted-foreground">{{ t('worker.allocated') }}</dt>
            <dd class="grid max-w-80 gap-2">
              <Meter
                v-if="worker.allocatable.cpu_m"
                :label="t('resources.cpu_m')"
                :used="worker.allocated.cpu_m"
                :limit="worker.allocatable.cpu_m"
                :text="
                  t('worker.allocatedOf', {
                    used: cores(worker.allocated.cpu_m),
                    of: cores(worker.allocatable.cpu_m),
                  })
                "
              />
              <Meter
                v-if="worker.allocatable.memory_mb"
                :label="t('resources.memory_mb')"
                :used="worker.allocated.memory_mb"
                :limit="worker.allocatable.memory_mb"
                :text="
                  t('worker.allocatedOf', {
                    used: size(worker.allocated.memory_mb, locale),
                    of: size(worker.allocatable.memory_mb, locale),
                  })
                "
              />
              <Meter
                v-if="worker.allocatable.storage_mb"
                :label="t('resources.storage_mb')"
                :used="worker.allocated.storage_mb"
                :limit="worker.allocatable.storage_mb"
                :text="
                  t('worker.allocatedOf', {
                    used: size(worker.allocated.storage_mb, locale),
                    of: size(worker.allocatable.storage_mb, locale),
                  })
                "
              />
            </dd>
          </template>
          <template v-if="Object.keys(worker.capacity.accelerators).length">
            <dt class="text-muted-foreground">{{ t('worker.devices') }}</dt>
            <dd>
              <span
                v-for="(count, name) in worker.capacity.accelerators"
                :key="name"
                class="mr-3 tabular-nums"
              >
                {{ name }} × {{ count }}
              </span>
            </dd>
          </template>
          <template v-if="worker.inventory.storage_classes.length">
            <dt class="text-muted-foreground">{{ t('worker.storageClasses') }}</dt>
            <dd class="font-mono text-xs leading-5">
              {{ worker.inventory.storage_classes.join(', ') }}
            </dd>
          </template>
          <dt class="text-muted-foreground">{{ t('worker.networkPolicies') }}</dt>
          <dd><NetworkCheck :check="worker.inventory.network_policies" /></dd>
          <template v-if="worker.inventory.runtime_classes.length">
            <dt class="text-muted-foreground">{{ t('worker.runtimeClasses') }}</dt>
            <dd class="font-mono text-xs leading-5">
              {{ worker.inventory.runtime_classes.join(', ') }}
            </dd>
          </template>
        </dl>
      </FormSection>

      <form @submit.prevent="saveScheduling">
        <FormSection
          :title="t('worker.scheduling')"
          :hint="
            worker.state === 'maintenance'
              ? t('worker.maintenanceSchedulingHint')
              : t('worker.schedulingHint')
          "
        >
          <fieldset :disabled="!manage || draining" class="flex flex-wrap items-end gap-4">
            <FormField :label="t('worker.state')">
              <Segmented
                :model-value="scheduling.state"
                :label="t('worker.state')"
                :options="[
                  { value: 'active', label: t('worker.active') },
                  { value: 'cordoned', label: t('worker.cordoned') },
                  { value: 'maintenance', label: t('worker.maintenance') },
                ]"
                @update:model-value="onStateSelect"
              />
            </FormField>
            <FormField :label="t('worker.weight')" class="w-28">
              <Input v-model="scheduling.weight" type="number" min="1" max="1000" required />
            </FormField>
            <div v-if="manage" class="flex flex-wrap items-center gap-2">
              <Button
                v-if="schedulingDirty"
                type="button"
                variant="ghost"
                @click="discardScheduling"
              >
                {{ t('worker.discard') }}
              </Button>
              <Button
                variant="outline"
                type="submit"
                :disabled="!schedulingDirty"
                :loading="updateScheduling.isPending.value"
              >
                {{ t('common.save') }}
              </Button>
            </div>
          </fieldset>
          <p v-if="schedulingDirty" class="text-warning text-xs font-medium">
            {{ t('worker.unsaved') }}
          </p>
        </FormSection>
      </form>

      <FormSection :title="t('worker.agents')" :hint="t('worker.agentsHint')">
        <p v-if="!worker.agents.length" class="text-muted-foreground">{{ t('worker.never') }}</p>
        <ul class="space-y-2">
          <AgentItem
            v-for="agent in connected"
            :key="agent.instance"
            :agent
            :version="meta?.version"
          />
        </ul>
        <!-- Agents that came and went, e.g. in a rollout: kept for a day, out of the way. -->
        <Collapsible v-if="gone.length">
          <CollapsibleTrigger as-child>
            <Button variant="ghost" size="sm" class="text-muted-foreground -ml-2.5">
              <ChevronRight class="transition-transform in-data-[state=open]:rotate-90" />
              {{ t('worker.disconnectedAgents', gone.length) }}
            </Button>
          </CollapsibleTrigger>
          <CollapsibleContent>
            <ul class="mt-2 space-y-2">
              <AgentItem v-for="agent in gone" :key="agent.instance" :agent />
            </ul>
          </CollapsibleContent>
        </Collapsible>
      </FormSection>

      <FormSection :title="t('worker.logs')" :hint="t('worker.logsHint')">
        <p v-if="!logs?.length" class="text-muted-foreground">{{ t('worker.noLogs') }}</p>
        <ol v-else class="bg-muted max-h-96 overflow-y-auto rounded-md p-3 font-mono text-xs">
          <li v-for="(line, i) in logs" :key="i" class="flex gap-2 py-0.5">
            <time :datetime="line.at" class="text-muted-foreground shrink-0">
              {{ new Date(line.at).toLocaleTimeString(locale) }}
            </time>
            <span
              class="w-12 shrink-0"
              :class="
                line.level === 'ERROR'
                  ? 'text-destructive'
                  : line.level === 'WARN'
                    ? 'text-warning'
                    : 'text-muted-foreground'
              "
              >{{ line.level }}</span
            >
            <span class="min-w-0 break-words">{{ line.message }}</span>
          </li>
        </ol>
      </FormSection>

      <form v-if="defaults" @submit.prevent="saveOverrides">
        <FormSection :title="t('worker.settings')" :hint="t('worker.settingsHint')">
          <SchemaForm
            :key="worker.id"
            v-model="overrides"
            :schema="defaults.schema as JsonSchema"
            :text="fieldText"
            :inherited="defaults.defaults"
            :disabled="!manage"
            @reset="resetOverride"
          />
          <footer v-if="manage" class="flex flex-wrap items-center justify-end gap-2">
            <span v-if="overridesDirty" class="text-warning mr-auto text-xs font-medium">
              {{ t('worker.unsaved') }}
            </span>
            <Button v-if="overridesDirty" type="button" variant="outline" @click="discardOverrides">
              {{ t('worker.discard') }}
            </Button>
            <Button
              type="submit"
              :disabled="!overridesDirty"
              :loading="updateOverrides.isPending.value"
            >
              {{ t('common.save') }}
            </Button>
          </footer>
        </FormSection>
      </form>
    </div>

    <aside class="space-y-5">
      <FormSection
        v-if="deploymentSummary"
        :title="t('worker.deployment')"
        :hint="t('worker.deploymentHint')"
      >
        <dl class="space-y-2 text-xs">
          <div class="flex items-start justify-between gap-2">
            <dt class="text-muted-foreground">{{ t('worker.exposureLabel') }}</dt>
            <dd class="text-right font-medium">
              {{ t(`worker.exposure.${deploymentSummary.exposureMode}`) }}
              <span
                v-if="deploymentSummary.ingressClass"
                class="text-muted-foreground block font-mono font-normal"
              >
                {{ deploymentSummary.ingressClass }}
              </span>
            </dd>
          </div>
          <div class="flex items-start justify-between gap-2">
            <dt class="text-muted-foreground">{{ t('worker.namespaces') }}</dt>
            <dd class="text-right font-mono">
              <span class="block">{{ deploymentSummary.releaseNamespace }}</span>
              <span class="text-muted-foreground block">{{
                deploymentSummary.workspaceNamespace
              }}</span>
            </dd>
          </div>
          <div class="flex items-start justify-between gap-2">
            <dt class="text-muted-foreground">{{ t('worker.domain') }}</dt>
            <dd class="max-w-44 truncate text-right font-mono">
              {{
                deploymentSummary.domain
                  ? `${deploymentSummary.scheme}://*.${deploymentSummary.domain}`
                  : t('worker.noDomain')
              }}
            </dd>
          </div>
          <div class="flex items-start justify-between gap-2">
            <dt class="text-muted-foreground">{{ t('worker.replicasLabel') }}</dt>
            <dd class="tabular-nums">{{ deploymentSummary.replicas }}</dd>
          </div>
        </dl>
        <Button
          v-if="manage"
          variant="outline"
          class="w-full"
          :as="RouterLink"
          :to="{ name: 'worker-install', params: { id: worker.id } }"
        >
          <Terminal aria-hidden="true" />{{ t('worker.deploymentAction') }}
        </Button>
      </FormSection>

      <FormSection
        :title="t('worker.token')"
        :hint="worker.bootstrapped ? t('worker.deployed') : t('worker.tokenHint')"
      >
        <p class="font-mono text-xs">{{ worker.token_prefix }}…</p>
        <div v-if="manage && !worker.bootstrapped" class="flex flex-wrap gap-2">
          <Button variant="outline" :loading="rotate.isPending.value" @click="rotateToken(false)">
            <KeyRound aria-hidden="true" />{{ t('worker.rotate') }}
          </Button>
          <Button
            variant="destructive"
            :loading="rotate.isPending.value"
            @click="rotateToken(true)"
          >
            {{ t('worker.revoke') }}
          </Button>
        </div>
      </FormSection>

      <FormSection v-if="manage" :title="t('worker.sidecarCa')" :hint="t('worker.sidecarCaHint')">
        <Button
          variant="outline"
          :loading="rotateCaAction.isPending.value"
          @click="rotateSidecarCa"
        >
          <ShieldCheck aria-hidden="true" />{{ t('worker.rotateCa') }}
        </Button>
      </FormSection>

      <FormSection v-if="manage" :title="t('worker.remove')" :hint="t('worker.removeConfirm')">
        <Button variant="destructive" @click="openRemove">
          <Trash2 aria-hidden="true" />{{ t('worker.remove') }}
        </Button>
      </FormSection>
    </aside>
  </div>
  <div v-else class="bg-muted mt-5 h-64 max-w-2xl animate-pulse rounded-xl" aria-busy="true" />

  <FormDialog
    v-if="worker"
    :open="modal.kind === 'resume'"
    :title="t('worker.resumeTitle', { name: worker.title || worker.name })"
    :description="t('worker.resumeBody')"
    :action="
      modal.kind === 'resume' && modal.target === 'cordoned'
        ? t('worker.resumeCordoned')
        : t('worker.resumeActive')
    "
    :loading="resume.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="modal.kind === 'resume' && resume.mutate(modal.target)"
  >
    <template v-if="modal.kind === 'resume'">
      <FormField :label="t('worker.resumeTarget')">
        <Segmented
          :model-value="modal.target"
          :label="t('worker.resumeTarget')"
          :options="[
            { value: 'active', label: t('worker.active') },
            { value: 'cordoned', label: t('worker.cordoned') },
          ]"
          @update:model-value="
            (next) =>
              (modal = { kind: 'resume', target: next === 'cordoned' ? 'cordoned' : 'active' })
          "
        />
      </FormField>
      <p class="text-muted-foreground text-sm">
        {{
          modal.target === 'cordoned'
            ? t('worker.resumeCordonedHint')
            : t('worker.resumeActiveHint')
        }}
      </p>
    </template>
  </FormDialog>
  <FormDialog
    :open="modal.kind === 'remove'"
    :title="t('worker.remove')"
    :description="t('worker.removeConfirm')"
    :action="t('worker.remove')"
    :loading="remove.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="modal.kind === 'remove' && remove.mutate(modal.force)"
  >
    <label v-if="inUse && modal.kind === 'remove'" class="flex items-start gap-3">
      <Checkbox
        :model-value="modal.force"
        class="mt-0.5"
        @update:model-value="(v) => (modal = { kind: 'remove', force: v === true })"
      />
      <span>
        <span class="font-medium">{{ t('worker.force') }}</span>
        <span class="text-muted-foreground block">
          {{ t('worker.forceHint', { workspaces: worker?.workspaces, volumes: worker?.volumes }) }}
        </span>
      </span>
    </label>
  </FormDialog>
</template>
