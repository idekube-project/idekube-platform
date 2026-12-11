<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Coins, Gauge, Server, TriangleAlert } from 'lucide-vue-next'
import { computed, ref, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, type Schemas, unwrap } from '@/api/client'
import { locationsQuery, metaQuery, apiQuery } from '@/api/query'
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
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import {
  freeEach,
  projectUsage,
  totalDevices,
  useTiers,
  workspaceFloor,
} from '@/composables/resourceForm'
import { duration } from '@/lib/format'
import {
  atLeast,
  useIdleLimits,
  useTeam,
  useTeamDetail,
  useWorkspaceAccess,
} from '@/composables/team'
import { useUsableTemplates, type UsableTemplate } from '@/composables/templates'
import { boundWorker, hasIncompleteMounts, mountable, normalizeMounts } from '@/lib/volumes'
import { useTeamVolumes } from '@/composables/volumes'
import { fieldErrors } from '@/i18n/errors'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const { current: currentTeam, creatable, select: selectTeam, everyone } = useTeam()
const { canAccess } = useWorkspaceAccess()
const id = route.params.id as string | undefined

const defaultTeam = computed(() =>
  atLeast(currentTeam.value?.my_role, 'member')
    ? currentTeam.value
    : (creatable.value.find((team) => team.personal) ?? creatable.value[0]),
)

const { data: meta, isFetched: metaSettled } = useQuery(metaQuery)
// Where the platform limits what workspaces send and receive, each has a limit.
const limited = computed(() => !!meta.value?.workspace.bandwidth_mbps)
const {
  data: workspace,
  error,
  refetch,
} = useQuery({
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
  id ? workspace.value?.team_id : chosenTeam.value || defaultTeam.value?.id,
)
const { data: team, isFetched: usageSettled } = useTeamDetail(() => teamId.value)
const usage = computed(() => team.value?.usage)
const creditState = computed(() => team.value?.credit.state)
const creditExhausted = computed(() => creditState.value === 'exhausted')
const creditFrozen = computed(() => creditState.value === 'frozen')
const creditBlocked = computed(() => creditExhausted.value || creditFrozen.value)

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
const STORAGE_FLOOR_MB = 128
function defaults(template?: UsableTemplate) {
  const resources = template?.published?.spec.resources
  const wanted = { ...FALLBACK, ...resources }
  const defaultTier = resources?.accelerator || resources?.accelerators?.[0] || ''
  const free = freeOf(defaultTier)
  const fit = (key: keyof typeof FALLBACK, floor = 0) => {
    const avail = free?.[key]
    if (avail == null) return wanted[key]
    return Math.max(floor, Math.min(wanted[key], avail))
  }
  const memory = fit('memory_mb', workspaceFloor.memory_mb)
  const gpuCount = fit('gpu', 0)
  const devices: Schemas['AcceleratorRequest'][] =
    gpuCount > 0 && defaultTier ? [{ class: defaultTier, count: gpuCount }] : []
  return {
    cpu_m: fit('cpu_m', workspaceFloor.cpu_m),
    memory_mb: memory,
    shm_mb: Math.min(resources?.shm_mb ?? 0, memory),
    devices,
    storage_mb: fit('storage_mb', STORAGE_FLOOR_MB),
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
  if (!metaSettled.value) return undefined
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
          start: !creditBlocked.value,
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

const initialMounts = ref<string>()
watch(
  draft,
  (initial) => {
    if (!id || !initial || initialMounts.value !== undefined) return
    initialMounts.value = JSON.stringify(normalizeMounts(initial.volumes))
  },
  { immediate: true },
)

// What a plugin asks of the workspace, under its name; nothing removes it.
function ask(plugin: string, asked: unknown) {
  const extensions = draft.value!.extensions as Record<string, unknown>
  if (asked === undefined) delete extensions[plugin]
  else extensions[plugin] = asked
}

type TeamSyncState = { status: 'idle' } | { status: 'awaiting_team'; teamId: string }
const teamSync = ref<TeamSyncState>({ status: 'idle' })
watch(
  () => draft.value?.team_id,
  (next, previous) => {
    if (id || !next) return
    chosenTeam.value = next
    if (previous && next !== previous && draft.value) {
      draft.value.volumes = []
      draft.value.worker_id = ''
      draft.value.extensions = {}
      knownVolumes.clear()
      teamSync.value = { status: 'awaiting_team', teamId: next }
    }
  },
)
watch(
  () => [
    draft.value?.cpu_m,
    draft.value?.memory_mb,
    draft.value?.shm_mb,
    draft.value?.devices,
    draft.value?.storage_mb,
    draft.value?.start,
  ],
  () => {
    if (teamSync.value.status === 'awaiting_team') {
      teamSync.value = { status: 'idle' }
    }
  },
)

watch(
  () => team.value,
  (detail) => {
    if (
      id ||
      !draft.value ||
      !detail ||
      teamSync.value.status !== 'awaiting_team' ||
      teamSync.value.teamId !== detail.id
    )
      return
    teamSync.value = { status: 'idle' }
    Object.assign(draft.value, defaults(template.value))
    draft.value.start = detail.credit.state !== 'exhausted' && detail.credit.state !== 'frozen'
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
// If templates recovered after a failed initial load, select the preferred one
// without falsely marking an untouched form dirty.
watch(
  () => templatePicker.preferred.value,
  (next) => {
    if (id || !draft.value || draft.value.template_id || !next) return
    const wasClean = !dirty.value
    draft.value.template_id = next.id
    Object.assign(draft.value, defaults(next))
    if (wasClean) settle()
  },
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
const {
  data: locations,
  isFetched: locationsFetched,
  error: locationsError,
} = useQuery(locationsQuery)
const acceptingLocations = computed(() => (locations.value ?? []).filter((w) => w.accepting))
const noAcceptingWorkers = computed(
  () =>
    !id && locationsFetched.value && !locationsError.value && acceptingLocations.value.length === 0,
)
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
  if (!classes.some(({ name }) => name === form.volume_class)) {
    const wasClean = !dirty.value
    form.volume_class = classes[0]?.name ?? ''
    if (wasClean) settle()
  }
})

// Whether it holds compute once saved: only then does the team's quota bound it.
const running = computed(() => (id ? workspace.value?.desired === 'running' : !!draft.value?.start))
// On edit, allow non-growing changes (renames, descriptions, unmounting) even
// when the team is currently over quota.
const resourceMax = computed(() => {
  if (!running.value || !free.value) return undefined
  if (!id || !workspace.value) return free.value
  return {
    ...free.value,
    cpu_m: Math.max(workspace.value.cpu_m, free.value.cpu_m),
    memory_mb: Math.max(workspace.value.memory_mb, free.value.memory_mb),
  }
})
const workspacesQuotaFull = computed(
  () => !id && !!usage.value && usage.value.used.workspaces >= usage.value.quota.workspaces,
)
const storageQuotaLow = computed(
  () =>
    !id &&
    !!template.value?.published?.spec.home &&
    free.value != null &&
    free.value.storage_mb < STORAGE_FLOOR_MB,
)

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
const submitDisabled = computed(
  () =>
    !canEdit.value ||
    (!id &&
      (!draft.value?.template_id || !!templatePicker.error.value || noAcceptingWorkers.value)),
)
const mountValidationError = ref(false)
watch(
  () => draft.value?.volumes,
  (mounts) => {
    if (mountValidationError.value && mounts && !hasIncompleteMounts(mounts)) {
      mountValidationError.value = false
    }
  },
  { deep: true },
)

const back = computed(() => ({ name: 'workspaces', query: id ? { ws: id } : {} }))
let createdWorkspaceId = ''
const save = useAction(
  async () => {
    const form = draft.value!
    const wanted = normalizeMounts(form.volumes)
    if (!id) {
      const wantedDevices = form.devices.filter((d) => d.class && d.count > 0)
      const created = await unwrap(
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
      createdWorkspaceId = created.id
      if (!everyone.value && created.team_id && created.team_id !== currentTeam.value?.id) {
        selectTeam(created.team_id)
      }
      return created
    }

    const mountsChanged =
      JSON.stringify(wanted) !==
      (initialMounts.value ?? JSON.stringify(normalizeMounts(mounted.value)))
    return unwrap(
      api.PATCH('/v1/workspaces/{workspace_id}', {
        params: { path: { workspace_id: id } },
        body: {
          ...buildPatchBody(form),
          mounts: mountsChanged ? wanted : undefined,
        },
      }),
    )
  },
  {
    invalidate: ['workspaces', 'teams', 'volumes'],
    success: () => t(id ? 'workspace.saved' : 'workspace.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push(
        id
          ? back.value
          : createdWorkspaceId
            ? { name: 'workspaces', query: { ws: createdWorkspaceId } }
            : { name: 'workspaces' },
      )
    },
  },
)
const saveErrors = computed(() => fieldErrors(save.error.value))

function submit() {
  if (submitDisabled.value || !draft.value) return
  if (hasIncompleteMounts(draft.value.volumes)) {
    mountValidationError.value = true
    return
  }
  save.mutate()
}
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
    :disabled="submitDisabled"
    :error
    :retry="() => void refetch()"
    @submit="submit"
  >
    <template v-if="draft">
      <div
        v-if="noAcceptingWorkers"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>
            {{
              t(
                (locations?.length ?? 0) === 0
                  ? 'workspace.noWorkers'
                  : 'workspace.noAcceptingWorkers',
              )
            }}
          </p>
          <Button
            v-if="can('worker:manage')"
            variant="outline"
            size="sm"
            :as="RouterLink"
            :to="(locations?.length ?? 0) === 0 ? '/workers/new' : { name: 'workers' }"
          >
            <Server />{{
              t(
                (locations?.length ?? 0) === 0
                  ? 'workspace.enrollWorker'
                  : 'workspace.manageWorkers',
              )
            }}
          </Button>
        </div>
      </div>

      <div
        v-if="creditBlocked && team"
        role="alert"
        class="flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
        :class="creditFrozen ? 'bg-destructive/10 text-destructive' : 'bg-warning/10 text-warning'"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>{{ t(`team.creditState.${creditState}`) }}</p>
          <Button
            variant="outline"
            size="sm"
            :as="RouterLink"
            :to="{ name: 'team', params: { id: team.id }, query: { tab: 'credits' } }"
          >
            <Coins />{{ t('workspace.manageCredits') }}
          </Button>
        </div>
      </div>

      <div
        v-if="(workspacesQuotaFull || storageQuotaLow) && team"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>
            {{
              t(workspacesQuotaFull ? 'workspace.quotaWorkspacesFull' : 'workspace.quotaStorageLow')
            }}
          </p>
          <Button
            variant="outline"
            size="sm"
            :as="RouterLink"
            :to="{ name: 'team', params: { id: team.id }, query: { tab: 'quota' } }"
          >
            <Gauge />{{ t('workspace.manageQuota') }}
          </Button>
        </div>
      </div>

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
        <FormField :label="t('common.name')" :error="saveErrors.name">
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
          :max="resourceMax"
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
          :min="{ storage_mb: STORAGE_FLOOR_MB }"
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
          :worker="where"
          :show-errors="mountValidationError"
          server-search
          :has-more="teamVolumes.hasMore.value"
          :loading="teamVolumes.loading.value"
          :error="teamVolumes.error.value"
          @search="(q) => (teamVolumes.search.value = q)"
          @load-more="teamVolumes.loadMore"
          @retry="teamVolumes.refetch()"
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
