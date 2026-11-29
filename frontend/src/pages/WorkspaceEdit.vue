<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { TriangleAlert } from 'lucide-vue-next'
import { computed, ref, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, type Schemas, unwrap } from '@/api/client'
import { locationsQuery, metaQuery, apiQuery, queriesOf } from '@/api/query'
import AcceleratorsEditor from '@/components/AcceleratorsEditor.vue'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import MountsEditor from '@/components/MountsEditor.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import TemplatePicker from '@/components/TemplatePicker.vue'
import VariablesSection from '@/components/VariablesSection.vue'
import WorkerField from '@/components/WorkerField.vue'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import {
  freeEach,
  projectUsage,
  totalDevices,
  useTiers,
  workspaceFloor,
} from '@/composables/resourceForm'
import { duration } from '@/lib/format'
import { useIdleLimits, useTeam, useTeamDetail, useWorkspaceAccess } from '@/composables/team'
import { useUsableTemplates, type UsableTemplate } from '@/composables/templates'
import { boundWorker, mountable, normalizeMounts } from '@/lib/volumes'
import { useTeamVolumes } from '@/composables/volumes'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const queryClient = useQueryClient()
const { current: currentTeam } = useTeam()
const { canAccess } = useWorkspaceAccess()
const id = route.params.id as string | undefined

const { data: meta } = useQuery(metaQuery)
// Where the platform limits what workspaces send and receive, each has a limit.
const limited = computed(() => !!meta.value?.workspace.bandwidth_mbps)
const { data: workspace, error } = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({
    params: { path: { workspace_id: id ?? '' } },
  })),
  enabled: !!id,
})
const templatePicker = useUsableTemplates(
  () => !id,
  () => (typeof route.query.template === 'string' ? route.query.template : undefined),
)

const chosenTeam = ref('')
const teamId = computed(() =>
  id ? workspace.value?.team_id : chosenTeam.value || currentTeam.value?.id,
)
const { data: team, isFetched: usageSettled } = useTeamDetail(() => teamId.value)
const usage = computed(() => team.value?.usage)

// How long the team lets its workspaces stay idle.
const { data: idle } = useIdleLimits(() => teamId.value)
const idleHint = computed(() =>
  idle.value?.max_s
    ? t('workspace.idleHintMax', {
        default: duration(idle.value.default_s, locale.value),
        max: duration(idle.value.max_s, locale.value),
      })
    : t('workspace.idleHintCreate'),
)
const usageWanted = computed(() => !!teamId.value)

const held = computed(() => {
  const running = workspace.value?.desired === 'running' ? workspace.value : undefined
  const devices = running?.devices?.length
    ? running.devices
    : running?.gpu && running.accelerator
      ? [{ class: running.accelerator, count: running.gpu }]
      : []
  return {
    cpu_m: running?.cpu_m ?? 0,
    memory_mb: running?.memory_mb ?? 0,
    gpu: running?.gpu ?? 0,
    accelerator: running?.accelerator ?? '',
    devices,
  }
})
// What the team has left of each dimension, counting what this workspace holds as free.
const freeOf = (tier: string) => freeEach(usage.value, held.value, tier)

type Amount = number | null
interface Draft {
  team_id: string
  template_id: string
  name: string
  description: string
  cpu_m: Amount
  memory_mb: Amount
  shm_mb: Amount
  bandwidth_mbps: Amount
  devices: Schemas['AcceleratorRequest'][]
  storage_mb: Amount
  volume_class: string
  worker_id: string
  volumes: Schemas['Mount'][]
  idle_minutes: Amount
  start: boolean
  auto_upgrade: boolean
  /** What plugins are asked, by their keys; their form sections fill it. */
  extensions: Schemas['WorkspaceExtensionsAsked']
}

const FALLBACK = { cpu_m: 2000, memory_mb: 4096, gpu: 0, storage_mb: 10240 }
function defaults(template?: UsableTemplate) {
  const resources = template?.published?.spec.resources
  const wanted = { ...FALLBACK, ...resources }
  const defaultTier = resources?.accelerator || resources?.accelerators?.[0] || ''
  const free = freeOf(defaultTier)
  const fit = (key: keyof typeof FALLBACK) => Math.min(wanted[key], free?.[key] ?? wanted[key])
  const memory = fit('memory_mb')
  const gpuCount = fit('gpu')
  const devices: Schemas['AcceleratorRequest'][] =
    gpuCount > 0 && defaultTier ? [{ class: defaultTier, count: gpuCount }] : []
  return {
    cpu_m: fit('cpu_m'),
    memory_mb: memory,
    shm_mb: Math.min(resources?.shm_mb ?? 0, memory),
    devices,
    storage_mb: fit('storage_mb'),
  }
}

const teamVolumes = useTeamVolumes(() => teamId.value)
// What it mounts is asked for apart: the team may have more volumes than a page holds.
const { data: mountedVolumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: { query: { workspace_id: id ?? '', all: true, limit: 100 } },
  })),
  select: (page) => page.items,
  enabled: !!id,
})
const knownVolumes = shallowReactive(new Map<string, Schemas['VolumeOut']>())
watch(
  [mountedVolumes, teamVolumes.volumes],
  ([mine, loaded]) => {
    for (const v of mine ?? []) knownVolumes.set(v.id, v)
    for (const v of loaded ?? []) knownVolumes.set(v.id, v)
  },
  { immediate: true },
)
const volumes = computed(() => {
  const mine = mountedVolumes.value ?? []
  const loaded = teamVolumes.volumes.value ?? []
  return [...mine, ...loaded.filter((v) => !mine.some(({ id }) => id === v.id))]
})
const allKnownVolumes = computed(() => [...knownVolumes.values()])
// What the workspace mounts now, as the form edits it.
const mounted = computed(() =>
  (mountedVolumes.value ?? [])
    .flatMap(({ id: volume_id, mounts }) =>
      mounts
        .filter(({ workspace_id }) => workspace_id === id)
        .map(({ mount_path, sub_path, read_only }) => ({
          volume_id,
          mount_path,
          sub_path: sub_path ?? '',
          read_only,
        })),
    )
    .sort((a, b) => a.mount_path.localeCompare(b.mount_path)),
)
const activeMounts = computed(() =>
  (mountedVolumes.value ?? [])
    .flatMap((v) =>
      v.auto_delete
        ? []
        : v.mounts
            .filter(({ workspace_id, read_only }) => workspace_id === id && !read_only)
            .map(({ mount_path }) => ({ path: mount_path, name: v.name })),
    )
    .sort((a, b) => a.path.localeCompare(b.path)),
)

const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (usageWanted.value && !usageSettled.value) return undefined
  if (!id) {
    const first = templatePicker.preferred.value
    return templatePicker.ready.value && teamId.value
      ? {
          team_id: teamId.value,
          template_id: first?.id ?? '',
          name: '',
          description: '',
          ...defaults(first),
          volume_class: meta.value?.worker.volume_classes[0]?.name ?? '',
          bandwidth_mbps: meta.value?.workspace.bandwidth_mbps || null,
          worker_id: '',
          volumes: [],
          idle_minutes: null,
          start: true,
          auto_upgrade: true,
          extensions: {},
        }
      : undefined
  }
  const ws = workspace.value
  const initialDevices: Schemas['AcceleratorRequest'][] = ws
    ? ws.devices.length
      ? ws.devices.map((d) => ({ ...d }))
      : ws.gpu > 0 && ws.accelerator
        ? [{ class: ws.accelerator, count: ws.gpu }]
        : []
    : []
  return (
    ws &&
    mountedVolumes.value && {
      team_id: ws.team_id,
      template_id: '',
      name: ws.name,
      description: ws.description,
      cpu_m: ws.cpu_m,
      memory_mb: ws.memory_mb,
      shm_mb: ws.shm_mb,
      bandwidth_mbps: ws.bandwidth_mbps || null,
      devices: initialDevices,
      storage_mb: 0,
      volume_class: '',
      worker_id: '',
      volumes: structuredClone(mounted.value),
      idle_minutes: ws.idle_timeout_s / 60,
      start: true,
      auto_upgrade: ws.auto_upgrade,
      extensions: {},
    }
  )
})

function buildPatchBody(form: Draft) {
  const wantedDevices = form.devices.filter((d) => d.class && d.count > 0)
  const idleTimeout =
    form.idle_minutes === null ? idle.value?.default_s : Math.round(form.idle_minutes * 60)
  return {
    name: form.name,
    description: form.description,
    cpu_m: form.cpu_m,
    memory_mb: form.memory_mb,
    shm_mb: form.shm_mb ?? 0,
    bandwidth_mbps: form.bandwidth_mbps ?? (limited.value ? undefined : 0),
    devices: wantedDevices,
    idle_timeout_s: idleTimeout,
    auto_upgrade: form.auto_upgrade,
  }
}

// Tracks already-committed steps on edit so a failed PUT /mounts retry never
// re-PATCHes unchanged settings or leaves the user unaware settings succeeded.
const savedSettingsJson = ref<string>()
const savedMountsJson = ref<string>()
const mountsPartialError = ref(false)
watch(
  draft,
  (initial) => {
    if (!id || !initial || savedSettingsJson.value !== undefined) return
    savedSettingsJson.value = JSON.stringify(buildPatchBody(initial))
    savedMountsJson.value = JSON.stringify(normalizeMounts(initial.volumes))
  },
  { immediate: true },
)

// What a plugin asks of the workspace, under its name; nothing removes it.
function ask(plugin: string, asked: unknown) {
  const extensions = draft.value!.extensions as Record<string, unknown>
  if (asked === undefined) delete extensions[plugin]
  else extensions[plugin] = asked
}

watch(
  () => draft.value?.team_id,
  (next) => {
    if (!id && next) chosenTeam.value = next
  },
)

const template = computed(() => templatePicker.byId(draft.value?.template_id))
const createMounts = computed(() => {
  const homePath = template.value?.published?.spec.home?.replace(/\/+$/, '') ?? ''
  return (draft.value?.volumes ?? [])
    .filter(({ mount_path, read_only }) => !read_only && !!mount_path.trim())
    .map(({ volume_id, mount_path }) => ({
      path: mount_path.trim().replace(/\/+$/, ''),
      name: knownVolumes.get(volume_id)?.name,
    }))
    .filter(({ path }) => path && path !== homePath)
})
watch(
  () => draft.value?.template_id,
  (next, previous) => previous && next && Object.assign(draft.value!, defaults(template.value)),
)

// The volumes it mounts decide where it runs, so those on a worker must all be on one.
const volumeWorker = computed(() =>
  boundWorker(
    allKnownVolumes.value,
    (draft.value?.volumes ?? []).map(({ volume_id }) => volume_id),
  ),
)
// Where it runs, or will, when that is known.
const where = computed(() =>
  id ? workspace.value?.worker.id : (volumeWorker.value ?? draft.value?.worker_id),
)
const mountableVolumes = computed(() =>
  volumes.value.filter((volume) => mountable(volume, id, where.value)),
)
const { data: locations } = useQuery(locationsQuery)
const location = computed(() => locations.value?.find(({ id }) => id === where.value))
const volumeClasses = computed(() =>
  (meta.value?.worker.volume_classes ?? []).filter(
    ({ name }) => !location.value || location.value.volume_classes.includes(name),
  ),
)

// A stopped workspace is checked against what its template publishes now.
const { data: published } = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({
    params: { path: { template_id: workspace.value?.template_id ?? '' } },
  })),
  enabled: () => workspace.value?.desired === 'stopped' && !!workspace.value.template_id,
  retry: false,
})
// The device classes, i.e. tiers, the workspace may choose from.
const tiers = useTiers(
  () => {
    if (!id) return template.value?.published?.spec.resources.accelerators ?? []
    const next = published.value?.published?.spec.resources.accelerators
    return workspace.value?.desired === 'stopped' && next
      ? next
      : (workspace.value?.accelerators ?? [])
  },
  () => location.value?.accelerators,
)
const free = computed(() => freeOf(''))
watch(volumeClasses, (classes) => {
  const form = draft.value
  if (id || !form) return
  if (!classes.some(({ name }) => name === form.volume_class))
    form.volume_class = classes[0]?.name ?? ''
})

// Whether it holds compute once saved: only then does the team's quota bound it.
const running = computed(() => (id ? workspace.value?.desired === 'running' : !!draft.value?.start))

const projected = computed(() => {
  if (!usage.value || !draft.value) return undefined
  const form = draft.value
  const each = {
    cpu_m: form.cpu_m ?? 0,
    memory_mb: form.memory_mb ?? 0,
    gpu: totalDevices({ gpu: 0, devices: form.devices }),
    accelerator: form.devices[0]?.class ?? '',
    devices: form.devices,
    storage_mb: form.storage_mb ?? 0,
  }
  return projectUsage(usage.value, held.value, each, 1, id ? 0 : 1, running.value)
})

const canEdit = computed(() => !id || (!!workspace.value && canAccess(workspace.value)))
const back = computed(() => ({ name: 'workspaces', query: id ? { ws: id } : {} }))
const save = useAction(
  async () => {
    const form = draft.value!
    const wanted = normalizeMounts(form.volumes)
    if (!id) {
      const wantedDevices = form.devices.filter((d) => d.class && d.count > 0)
      return unwrap(
        api.POST('/v1/workspaces', {
          body: {
            name: form.name,
            description: form.description,
            cpu_m: form.cpu_m,
            memory_mb: form.memory_mb,
            shm_mb: form.shm_mb ?? 0,
            // Left empty, the platform's; where it limits none, none.
            bandwidth_mbps: form.bandwidth_mbps ?? (limited.value ? undefined : 0),
            devices: wantedDevices,
            idle_timeout_s: form.idle_minutes === null ? null : Math.round(form.idle_minutes * 60),
            team_id: form.team_id,
            template_id: form.template_id,
            start: form.start,
            storage_mb: template.value?.published?.spec.home ? form.storage_mb : undefined,
            volume_class: form.volume_class,
            worker_id: volumeWorker.value || !form.worker_id ? undefined : form.worker_id,
            volumes: wanted,
            extensions: form.extensions,
          },
        }),
      )
    }

    const patchBody = buildPatchBody(form)
    const patchJson = JSON.stringify(patchBody)
    const mountsJson = JSON.stringify(wanted)
    const needsSettings = patchJson !== savedSettingsJson.value
    const needsMounts =
      mountsJson !== (savedMountsJson.value ?? JSON.stringify(normalizeMounts(mounted.value)))

    let saved: unknown
    if (needsSettings || !needsMounts) {
      saved = await unwrap(
        api.PATCH('/v1/workspaces/{workspace_id}', {
          params: { path: { workspace_id: id } },
          body: patchBody,
        }),
      )
      savedSettingsJson.value = patchJson
    }
    if (needsMounts) {
      try {
        saved = await unwrap(
          api.PUT('/v1/workspaces/{workspace_id}/mounts', {
            params: { path: { workspace_id: id } },
            body: { mounts: wanted },
          }),
        )
        savedMountsJson.value = mountsJson
        mountsPartialError.value = false
      } catch (err) {
        if (needsSettings) {
          mountsPartialError.value = true
          void queryClient.invalidateQueries(queriesOf('workspaces', 'teams', 'volumes'))
        }
        throw err
      }
    }
    mountsPartialError.value = false
    return saved
  },
  {
    invalidate: ['workspaces', 'teams', 'volumes'],
    success: () => t(id ? 'workspace.saved' : 'workspace.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push(back.value)
    },
  },
)
</script>

<template>
  <FormPage
    :title="id ? t('workspace.editTitle', { name: workspace?.name ?? '' }) : t('workspace.create')"
    :back
    :back-label="t('nav.workspaces')"
    :action="id ? t('common.save') : t('workspace.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :disabled="!canEdit"
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <p
        v-if="mountsPartialError"
        role="alert"
        class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('workspace.mountsPartialError') }}
      </p>
      <p
        v-if="workspace?.desired === 'running'"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('workspace.restartNote') }}
      </p>

      <FormSection v-if="!id" :title="t('workspace.template')">
        <TemplatePicker v-model="draft.template_id" :picker="templatePicker" />
      </FormSection>

      <FormSection :title="t('form.basics')">
        <TeamField v-if="!id" v-model="draft.team_id" />
        <FormField :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="64" autocomplete="off" />
        </FormField>
        <FormField :label="t('common.description')" :hint="t('form.optional')">
          <Input v-model="draft.description" autocomplete="off" />
        </FormField>
        <WorkerField v-if="!id" v-model="draft.worker_id" :fixed="volumeWorker" />
      </FormSection>

      <FormSection :title="t('workspace.resources')">
        <ResourceFields
          v-model="draft"
          :keys="['cpu_m', 'memory_mb']"
          :min="workspaceFloor"
          :max="running ? free : undefined"
        />
        <AcceleratorsEditor
          v-if="tiers.length || draft.devices.length"
          v-model="draft.devices"
          :tiers
          :worker-id="where"
          :usage
          :held
          :running
        />
        <ResourceFields
          v-model="draft"
          :keys="['shm_mb']"
          :max="{ shm_mb: draft.memory_mb }"
          :labels="{ shm_mb: t('workspace.shm') }"
        />
        <p class="text-muted-foreground text-xs">{{ t('workspace.shmHint') }}</p>
        <ResourceFields
          v-if="limited || draft.bandwidth_mbps"
          v-model="draft"
          :keys="['bandwidth_mbps']"
          :min="limited ? { bandwidth_mbps: 1 } : undefined"
          :optional="limited ? undefined : t('workspace.unlimited')"
        />
      </FormSection>

      <FormSection
        v-if="!id && template?.published?.spec.home"
        :title="t('resources.storage_mb')"
        :hint="t('workspace.storageHint')"
      >
        <ResourceFields
          v-model="draft"
          :keys="['storage_mb']"
          :max="free"
          :min="{ storage_mb: 128 }"
          :labels="{ storage_mb: t('workspace.homeSize') }"
        />
        <FormField v-if="volumeClasses.length > 1" :label="t('volume.class')">
          <OptionSelect
            v-model="draft.volume_class"
            :options="volumeClasses.map(({ name, title }) => ({ value: name, label: title }))"
          />
        </FormField>
      </FormSection>

      <FormSection
        :title="t('workspace.volumes')"
        :hint="t(id ? 'workspace.mountsHint' : 'workspace.volumesHint')"
      >
        <MountsEditor
          v-model="draft.volumes"
          :volumes="mountableVolumes"
          :team="teamId"
          server-search
          :has-more="teamVolumes.hasMore.value"
          :loading="teamVolumes.loading.value"
          @search="(q) => (teamVolumes.search.value = q)"
          @load-more="teamVolumes.loadMore"
        />
      </FormSection>

      <ModuleSlot
        v-if="!id"
        :extensions="draft.extensions"
        name="workspace.form"
        :template="template"
        :team="draft.team_id"
        :mounts="createMounts"
        @ask="ask"
      />

      <FormSection :title="t('workspace.lifecycle')">
        <FormField :label="t('workspace.idleTimeout')" :hint="idleHint">
          <Input
            v-model="draft.idle_minutes"
            type="number"
            :min="idle?.max_s ? 1 : 0"
            :max="idle?.max_s ? idle.max_s / 60 : undefined"
            step="1"
            :placeholder="String((idle?.default_s ?? meta?.workspace.idle_timeout_s ?? 0) / 60)"
            :suffix="t('common.minutes')"
          />
        </FormField>
        <label v-if="!id" class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('workspace.startNow') }}</span>
          <Switch v-model="draft.start" />
        </label>
        <FormField
          v-if="id && workspace?.template_id"
          :label="t('workspace.autoUpgrade')"
          :hint="
            workspace.required_revision
              ? t('workspace.revisionRequired', { revision: workspace.required_revision })
              : t('workspace.autoUpgradeHint')
          "
        >
          <Switch v-model="draft.auto_upgrade" :aria-label="t('workspace.autoUpgrade')" />
        </FormField>
      </FormSection>
    </template>

    <template #aside>
      <dl v-if="template" class="space-y-1">
        <dt class="text-muted-foreground text-xs">{{ t('workspace.template') }}</dt>
        <dd class="font-medium">{{ template.name }}</dd>
      </dl>
      <div v-if="projected">
        <h3 class="text-muted-foreground mb-3 text-xs">
          {{ t(id ? 'usage.afterSave' : 'usage.afterCreate') }}
        </h3>
        <UsageMeters :usage="projected" />
      </div>
    </template>

    <template v-if="id && workspace && canEdit" #after>
      <div class="space-y-1 pt-2">
        <h3 class="text-sm font-semibold">{{ t('workspace.liveSections') }}</h3>
        <p class="text-muted-foreground text-xs">{{ t('workspace.liveSectionsHint') }}</p>
      </div>
      <div class="border-border bg-card rounded-xl border p-5">
        <VariablesSection
          :workspace="workspace.id"
          :title="t('variables.workspaceTitle')"
          :hint="t('variables.workspaceHint')"
          :locked="!!workspace.managed"
        />
      </div>
      <ModuleSlot name="workspace.edit" :workspace :mounts="activeMounts" card />
    </template>
  </FormPage>
</template>
