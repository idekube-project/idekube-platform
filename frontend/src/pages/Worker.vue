<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ArrowLeft, CircleAlert, KeyRound, Play, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import NetworkCheck from '@/components/NetworkCheck.vue'
import FormSection from '@/components/FormSection.vue'
import SchemaForm from '@/components/SchemaForm.vue'
import WorkerInstall from '@/components/WorkerInstall.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import { Input } from '@/components/ui/input'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { relativeTime, size } from '@/lib/format'
import { clone, type Field as SchemaField, type JsonSchema } from '@/lib/schemaForm'
import { workerStatus } from '@/lib/workers'

const { t, te, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const id = computed(() => route.params.id as string)
const manage = computed(() => can('worker:manage'))

const { data: worker, error } = useQuery({
  ...apiQuery('/v1/workers/{worker_id}', () => ({ params: { path: { worker_id: id.value } } })),
  refetchInterval: 15_000,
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

const scheduling = ref({ state: 'active', weight: 1 as number | null })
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

const update = useAction(
  (body: Record<string, unknown>) =>
    unwrap(
      api.PATCH('/v1/workers/{worker_id}', { params: { path: { worker_id: id.value } }, body }),
    ),
  { invalidate: ['workers'], success: () => t('worker.saved') },
)
const fieldLabel = (field: SchemaField) => {
  const key = `settings.fields.worker.${field.key}`
  return te(key) ? t(key) : field.title
}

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

const resume = useAction(
  () =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/resume', { params: { path: { worker_id: id.value } } }),
    ),
  { invalidate: ['workers'], success: () => t('worker.resumed') },
)
async function resumeWorker() {
  const ok = await confirm({
    title: t('worker.resumeTitle', { name: worker.value?.title || worker.value?.name }),
    body: t('worker.resumeBody'),
    action: t('worker.resume'),
  })
  if (ok) resume.mutate()
}
const held = computed(
  () => worker.value?.state === 'maintenance' || !!worker.value?.agents.some((a) => a.maintenance),
)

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
  <div v-else-if="worker" class="mt-5 grid items-start gap-5 lg:grid-cols-[minmax(0,42rem)_20rem]">
    <div class="space-y-5">
      <section
        v-if="held"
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
        </div>
        <Button
          v-if="manage"
          variant="outline"
          :loading="resume.isPending.value"
          @click="resumeWorker"
        >
          <Play aria-hidden="true" />{{ t('worker.resume') }}
        </Button>
      </section>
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

      <form @submit.prevent="update.mutate(scheduling)">
        <FormSection :title="t('worker.scheduling')" :hint="t('worker.schedulingHint')">
          <fieldset :disabled="!manage" class="flex flex-wrap items-end gap-4">
            <FormField v-if="worker.state !== 'maintenance'" :label="t('worker.state')">
              <Segmented
                v-model="scheduling.state"
                :label="t('worker.state')"
                :options="[
                  { value: 'active', label: t('worker.active') },
                  { value: 'cordoned', label: t('worker.cordoned') },
                  { value: 'maintenance', label: t('worker.maintenance') },
                ]"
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
          <li
            v-for="agent in worker.agents"
            :key="agent.instance"
            class="bg-muted space-y-1 rounded-md px-3 py-2"
          >
            <div class="flex flex-wrap items-center gap-2">
              <span class="truncate font-mono text-xs">{{ agent.instance }}</span>
              <Badge :variant="agent.connected ? 'soft' : 'muted'">
                {{ agent.connected ? t('worker.connected') : t('worker.disconnected') }}
              </Badge>
              <span class="text-muted-foreground font-mono text-xs">{{ agent.version }}</span>
              <span v-if="agent.connected && agent.replica" class="text-muted-foreground text-xs">
                {{ t('worker.replica', { replica: agent.replica }) }}
              </span>
              <span v-if="agent.seen_at" class="text-muted-foreground ml-auto text-xs">
                {{ relativeTime(agent.seen_at, locale) }}
              </span>
            </div>
            <p
              v-if="meta && agent.version && agent.version !== meta.version"
              class="text-warning text-xs"
            >
              {{ t('worker.skew', { version: agent.version }) }}
            </p>
            <p v-if="agent.connected && agent.unready" class="text-warning text-xs">
              {{ t('worker.unready', { reason: agent.unready }) }}
            </p>
            <p v-if="agent.connected && agent.synced_at" class="text-muted-foreground text-xs">
              {{ t('worker.synced', { when: relativeTime(agent.synced_at, locale) }) }}
            </p>
            <p v-if="agent.maintenance" class="text-warning text-xs">
              {{ t('worker.held', { reason: agent.maintenance }) }}
            </p>
            <p v-if="agent.last_error && !agent.connected" class="text-destructive text-xs">
              {{ t('worker.refused', { error: agent.last_error }) }}
            </p>
          </li>
        </ul>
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
            :label="fieldLabel"
            :placeholders="defaults.defaults"
            sparse
            :disabled="!manage"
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
