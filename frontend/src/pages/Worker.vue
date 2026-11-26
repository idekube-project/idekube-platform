<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  ArrowLeft,
  Ban,
  ChevronRight,
  CircleAlert,
  KeyRound,
  LogOut,
  Play,
  Trash2,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import NetworkCheck from '@/components/NetworkCheck.vue'
import FormSection from '@/components/FormSection.vue'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { useSettingsText } from '@/components/settings/text'
import WorkerInstall from '@/components/WorkerInstall.vue'
import AgentItem from '@/components/AgentItem.vue'
import { Badge } from '@/components/ui/badge'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import FormField from '@/components/common/FormField.vue'
import Meter from '@/components/common/Meter.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import { Input } from '@/components/ui/input'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { relativeTime, size } from '@/lib/format'
import { clone, type JsonSchema } from '@/lib/schemaForm'
import { workerStatus } from '@/lib/workers'

const { t, locale } = useI18n()
const cores = (m: number) => t('worker.cores', { n: Math.round(m / 100) / 10 })
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const id = computed(() => route.params.id as string)
const manage = computed(() => can('worker:manage'))

const { data: worker, error } = useQuery({
  ...apiQuery('/v1/workers/{worker_id}', () => ({ params: { path: { worker_id: id.value } } })),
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

const scheduling = ref({ state: 'active', weight: 1 as number | null })
const statePickerKey = ref(0)
const overrides = ref<Record<string, unknown>>({})
watch(
  () => worker.value?.id,
  () => {
    if (!worker.value) return
    scheduling.value = { state: worker.value.state, weight: worker.value.weight }
    overrides.value = clone(worker.value.overrides)
  },
  { immediate: true },
)
watch(
  () => worker.value?.state,
  (state) => {
    if (state) scheduling.value.state = state
  },
)

const update = useAction(
  (body: Record<string, unknown>) =>
    unwrap(
      api.PATCH('/v1/workers/{worker_id}', { params: { path: { worker_id: id.value } }, body }),
    ),
  { invalidate: ['workers'], success: () => t('worker.saved') },
)
function saveScheduling() {
  const body: Record<string, unknown> = { weight: scheduling.value.weight }
  if (worker.value?.state !== 'maintenance') {
    body.state = scheduling.value.state
  }
  update.mutate(body)
}
const fieldText = useSettingsText().fieldText(() => 'worker')

const installing = ref(false)
const token = ref('')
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
  const action = revoke ? t('worker.revoke') : t('worker.rotate')
  const ok = await confirm({
    title: action,
    body: revoke ? t('worker.revokeConfirm') : t('worker.rotateConfirm'),
    action,
  })
  if (!ok) return
  rotate.mutate(revoke, {
    onSuccess: (rotated) => {
      token.value = rotated.token
      installing.value = true
    },
  })
}

type ResumeState = 'active' | 'cordoned'
const resuming = ref(false)
const resumeTarget = ref<ResumeState>('active')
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
      resuming.value = false
    },
  },
)
function openResume(target: ResumeState) {
  resumeTarget.value = target
  resuming.value = true
}
function onStateSelect(next: string) {
  if (worker.value?.state === 'maintenance') {
    if (next === 'active' || next === 'cordoned') {
      openResume(next)
    }
    // Reset Segmented back to maintenance: leaving maintenance goes through resume confirmation.
    statePickerKey.value++
    return
  }
  scheduling.value.state = next
}
const held = computed(
  () => worker.value?.state === 'maintenance' || !!worker.value?.agents.some((a) => a.maintenance),
)
const draining = computed(() => worker.value?.state === 'draining')
const MANUAL_MAINTENANCE = 'an administrator put the worker in maintenance'
const safetyHeld = computed(
  () =>
    !!worker.value?.maintenance_reason ||
    !!worker.value?.agents.some(
      (a) => a.connected && a.maintenance && a.maintenance !== MANUAL_MAINTENANCE,
    ),
)
const canDrain = computed(
  () => worker.value?.state === 'maintenance' && !!worker.value.online && !safetyHeld.value,
)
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

const removing = ref(false)
const force = ref(false)
const inUse = computed(() => (worker.value?.workspaces ?? 0) + (worker.value?.volumes ?? 0) > 0)
const remove = useAction(
  () =>
    unwrap(
      api.DELETE('/v1/workers/{worker_id}', {
        params: { path: { worker_id: id.value }, query: { force: force.value } },
      }),
    ),
  {
    invalidate: ['workers'],
    success: () => t('worker.removed'),
    done: () => router.push({ name: 'workers' }),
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
    </div>
  </div>

  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  />
  <div
    v-else-if="worker"
    class="mt-5 grid grid-cols-[minmax(0,1fr)] items-start gap-5 lg:grid-cols-[minmax(0,42rem)_20rem]"
  >
    <div class="space-y-5">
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
              worker.agents.find((a) => a.maintenance)?.maintenance ||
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
            :loading="resume.isPending.value && resumeTarget === 'cordoned'"
            @click="openResume('cordoned')"
          >
            <Ban aria-hidden="true" />{{ t('worker.resumeCordoned') }}
          </Button>
          <Button
            variant="outline"
            :loading="resume.isPending.value && resumeTarget === 'active'"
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
        <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
          <dt class="text-muted-foreground">{{ t('worker.name') }}</dt>
          <dd class="font-mono text-xs leading-5">{{ worker.name }}</dd>
          <dt class="text-muted-foreground">{{ t('worker.domain') }}</dt>
          <dd class="font-mono text-xs leading-5">
            {{ worker.domain ? `${worker.scheme}://*.${worker.domain}` : t('worker.noDomain') }}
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
          <dd class="tabular-nums">{{ worker.volumes }}</dd>
          <template v-if="worker.inventory.cpu_m">
            <dt class="text-muted-foreground">{{ t('worker.capacity') }}</dt>
            <dd class="tabular-nums">
              {{ t('worker.cores', { n: Math.round(worker.inventory.cpu_m / 1000) }) }} ·
              {{ size(worker.inventory.memory_mb, locale) }}
            </dd>
            <dt class="text-muted-foreground">{{ t('worker.allocated') }}</dt>
            <dd class="grid max-w-80 gap-2">
              <Meter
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
            </dd>
          </template>
          <template v-if="Object.keys(worker.inventory.accelerators).length">
            <dt class="text-muted-foreground">{{ t('worker.devices') }}</dt>
            <dd>
              <span
                v-for="(count, name) in worker.inventory.accelerators"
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
                :key="statePickerKey"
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
            <Button
              v-if="manage"
              variant="outline"
              type="submit"
              :loading="update.isPending.value"
              >{{ t('common.save') }}</Button
            >
          </fieldset>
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

      <form v-if="defaults" @submit.prevent="update.mutate({ overrides })">
        <FormSection :title="t('worker.settings')" :hint="t('worker.settingsHint')">
          <SchemaForm
            v-model="overrides"
            :schema="defaults.schema as JsonSchema"
            :text="fieldText"
            :inherited="defaults.defaults"
            :disabled="!manage"
            @reset="(key) => delete overrides[key]"
          />
          <footer v-if="manage" class="flex justify-end">
            <Button type="submit" :loading="update.isPending.value">{{ t('common.save') }}</Button>
          </footer>
        </FormSection>
      </form>
    </div>

    <aside class="space-y-5">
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
      <FormSection v-if="manage" :title="t('worker.remove')" :hint="t('worker.removeConfirm')">
        <Button variant="destructive" @click="removing = true"
          ><Trash2 aria-hidden="true" />{{ t('worker.remove') }}</Button
        >
      </FormSection>
    </aside>
  </div>
  <div v-else class="bg-muted mt-5 h-64 max-w-2xl animate-pulse rounded-xl" aria-busy="true" />

  <WorkerInstall
    v-if="worker"
    v-model:open="installing"
    :name="worker.name"
    :token
    :domain="worker.domain"
  />
  <FormDialog
    v-if="worker"
    v-model:open="resuming"
    :title="t('worker.resumeTitle', { name: worker.title || worker.name })"
    :description="t('worker.resumeBody')"
    :action="resumeTarget === 'cordoned' ? t('worker.resumeCordoned') : t('worker.resumeActive')"
    :loading="resume.isPending.value"
    @submit="resume.mutate(resumeTarget)"
  >
    <FormField :label="t('worker.resumeTarget')">
      <Segmented
        v-model="resumeTarget"
        :label="t('worker.resumeTarget')"
        :options="[
          { value: 'active', label: t('worker.active') },
          { value: 'cordoned', label: t('worker.cordoned') },
        ]"
      />
    </FormField>
    <p class="text-muted-foreground text-sm">
      {{
        resumeTarget === 'cordoned' ? t('worker.resumeCordonedHint') : t('worker.resumeActiveHint')
      }}
    </p>
  </FormDialog>
  <FormDialog
    v-model:open="removing"
    :title="t('worker.remove')"
    :description="t('worker.removeConfirm')"
    :action="t('worker.remove')"
    :loading="remove.isPending.value"
    @submit="remove.mutate()"
  >
    <label v-if="inUse" class="flex items-start gap-3">
      <Checkbox :model-value="force" class="mt-0.5" @update:model-value="force = $event === true" />
      <span>
        <span class="font-medium">{{ t('worker.force') }}</span>
        <span class="text-muted-foreground block">
          {{ t('worker.forceHint', { workspaces: worker?.workspaces, volumes: worker?.volumes }) }}
        </span>
      </span>
    </label>
  </FormDialog>
</template>
