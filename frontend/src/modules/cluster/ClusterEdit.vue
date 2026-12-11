<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Coins, Server, TriangleAlert } from 'lucide-vue-next'
import { computed, ref, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, locationsQuery, metaQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import MountsEditor from '@/components/MountsEditor.vue'
import ResourceFields, { type ResourceKey } from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import TemplatePicker from '@/components/TemplatePicker.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import WorkerField from '@/components/WorkerField.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import {
  freeEach,
  projectUsage,
  useTierLabel,
  useTiers,
  workspaceFloor,
} from '@/composables/resourceForm'
import { duration } from '@/lib/format'
import { useTeamVolumes, useVolumesById } from '@/composables/volumes'
import {
  atLeast,
  useIdleLimits,
  useTeam,
  useTeamDetail,
  useWorkspaceAccess,
} from '@/composables/team'
import { useUsableTemplates, type UsableTemplate } from '@/composables/templates'
import { fieldErrors } from '@/i18n/errors'
import { boundWorker, hasIncompleteMounts, mountable, normalizeMounts } from '@/lib/volumes'

// The form of a workspace, of each node alike, and what a cluster adds: how
// many nodes, and the volumes they all mount.
const { t, locale } = useI18n()
const { can } = useMe()
const { title: tierTitle, description: tierDescription } = useAccelerators()
const tierLabel = useTierLabel()
const router = useRouter()
// With an id, the form changes that cluster; without, it creates one.
const route = useRoute()
const id = route.params.id as string | undefined
const { current, creatable, select: selectTeam, everyone } = useTeam()
const { canAccess } = useWorkspaceAccess()

const defaultTeam = computed(() =>
  atLeast(current.value?.my_role, 'member')
    ? current.value
    : (creatable.value.find((team) => team.personal) ?? creatable.value[0]),
)

const clusterQuery = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}', () => ({ params: { path: { cluster_id: id! } } })),
  enabled: !!id,
})
const cluster = clusterQuery.data
// What a node is, as the first one shows.
const firstNode = computed(() => cluster.value?.nodes[0]?.workspace_id)
const nodeQuery = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({
    params: { path: { workspace_id: firstNode.value ?? '' } },
  })),
  enabled: () => !!firstNode.value,
})
const node = nodeQuery.data
const loadError = computed(() => clusterQuery.error.value ?? nodeQuery.error.value)
function retryLoad() {
  if (clusterQuery.error.value) void clusterQuery.refetch()
  if (nodeQuery.error.value) void nodeQuery.refetch()
}

const { data: meta, isFetched: metaSettled } = useQuery(metaQuery)
const { data: settingsSections } = useQuery({
  ...apiQuery('/v1/settings'),
  enabled: () => can('settings:read'),
  staleTime: 60_000,
})
const configuredMaxSize = computed<number | undefined>(() => {
  const raw = settingsSections.value?.find((s) => s.name === 'cluster')?.value?.max_size
  return typeof raw === 'number' && Number.isInteger(raw) && raw >= 2 && raw <= 64 ? raw : undefined
})
const maxSize = computed(() => configuredMaxSize.value ?? 64)

const templatePicker = useUsableTemplates(
  () => !id,
  () => (typeof route.query.template === 'string' ? route.query.template : undefined),
)

const chosenTeam = ref('')
const teamId = computed(() =>
  id ? cluster.value?.team_id : chosenTeam.value || defaultTeam.value?.id,
)
const { data: team, isFetched: teamSettled } = useTeamDetail(() => teamId.value)
const creditState = computed(() => team.value?.credit.state)
const creditFrozen = computed(() => creditState.value === 'frozen')
const creditBlocked = computed(
  () => creditState.value === 'exhausted' || creditState.value === 'frozen',
)

const STORAGE_FLOOR_MB = 128
function templateResources(chosen?: UsableTemplate) {
  const resources = chosen?.published?.spec.resources
  if (!resources) {
    return {
      cpu_m: null as number | null,
      memory_mb: null as number | null,
      shm_mb: null as number | null,
      gpu: 0,
      accelerator: '',
      storage_mb: null as number | null,
    }
  }
  return {
    cpu_m: resources.cpu_m,
    memory_mb: resources.memory_mb,
    shm_mb: Math.min(resources.shm_mb ?? 0, resources.memory_mb),
    gpu: resources.gpu ?? 0,
    accelerator: resources.accelerator ?? resources.accelerators?.[0] ?? '',
    storage_mb: chosen.published?.spec.home ? resources.storage_mb : null,
  }
}

type Amount = number | null
interface Draft {
  team_id: string
  template_id: string
  name: string
  description: string
  size: Amount
  cpu_m: Amount
  memory_mb: Amount
  shm_mb: Amount
  gpu: Amount
  accelerator: string
  storage_mb: Amount
  volume_class: string
  worker_id: string
  mounts: Schemas['Mount'][]
  idle_minutes: Amount
  start: boolean
  auto_upgrade: boolean
  extensions: Schemas['WorkspaceExtensionsAsked']
}

const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (id) {
    const c = cluster.value
    return (
      c &&
      node.value && {
        team_id: c.team_id,
        template_id: '',
        name: c.name,
        description: c.description,
        size: c.nodes.length,
        cpu_m: c.cpu_m,
        memory_mb: c.memory_mb,
        shm_mb: c.shm_mb,
        gpu: c.gpu,
        accelerator: c.accelerator || (node.value.accelerators[0] ?? ''),
        storage_mb: null,
        volume_class: '',
        worker_id: c.worker_id,
        mounts: c.mounts.map((mount) => ({ ...mount, sub_path: mount.sub_path ?? '' })),
        idle_minutes: c.idle_timeout_s / 60,
        start: false,
        auto_upgrade: c.auto_upgrade,
        extensions: {},
      }
    )
  }
  if (!metaSettled.value || !templatePicker.ready.value || !teamId.value || !teamSettled.value) {
    return undefined
  }
  const first = templatePicker.preferred.value
  return {
    team_id: teamId.value,
    template_id: first?.id ?? '',
    name: '',
    description: '',
    size: 2,
    ...templateResources(first),
    volume_class: meta.value?.worker.volume_classes[0]?.name ?? '',
    worker_id: '',
    mounts: [],
    idle_minutes: null,
    start: !creditBlocked.value,
    auto_upgrade: true,
    extensions: {},
  }
})
// What a plugin asks of each node, under its name.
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
      draft.value.mounts = []
      draft.value.worker_id = ''
      draft.value.extensions = {}
      knownVolumes.clear()
      teamSync.value = { status: 'awaiting_team', teamId: next }
    }
  },
)
watch(
  () => draft.value?.start,
  () => {
    if (teamSync.value.status === 'awaiting_team') teamSync.value = { status: 'idle' }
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
    draft.value.start = detail.credit.state !== 'exhausted' && detail.credit.state !== 'frozen'
  },
)

const template = computed(() => templatePicker.byId(draft.value?.template_id))
// Each node takes the template's resources when the user switches templates.
watch(
  () => draft.value?.template_id,
  (next, previous) => {
    if (!previous || !next || !draft.value) return
    Object.assign(draft.value, templateResources(template.value))
  },
)
watch(
  () => templatePicker.preferred.value,
  (next) => {
    if (id || !draft.value || draft.value.template_id || !next) return
    const wasClean = !dirty.value
    draft.value.template_id = next.id
    Object.assign(draft.value, templateResources(next))
    if (wasClean) settle()
  },
)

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
const reachable = useTeamVolumes(() => teamId.value, { sharedOnly: true })
const mountedById = useVolumesById(
  () => cluster.value?.mounts.map(({ volume_id }) => volume_id) ?? [],
)
const knownVolumes = shallowReactive(new Map<string, Schemas['VolumeOut']>())
watch(
  [mountedById, reachable.volumes],
  ([mine, loaded]) => {
    for (const v of mine) knownVolumes.set(v.id, v)
    for (const v of loaded) knownVolumes.set(v.id, v)
  },
  { immediate: true },
)
const teamVolumes = computed(() => {
  const mine = mountedById.value
  const loaded = reachable.volumes.value
  return [...mine, ...loaded.filter((v) => !mine.some(({ id }) => id === v.id))]
})
const allKnownVolumes = computed(() => [...knownVolumes.values()])
// A cluster stays on its worker; a new one goes where its volumes are.
const volumeWorker = computed(
  () =>
    cluster.value?.worker_id ??
    boundWorker(
      allKnownVolumes.value,
      (draft.value?.mounts ?? []).map(({ volume_id }) => volume_id),
    ),
)
const where = computed(() => volumeWorker.value ?? draft.value?.worker_id)
const mountableVolumes = computed(() =>
  teamVolumes.value.filter((volume) => mountable(volume, undefined, where.value)),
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

// The device classes each node may choose from: those its template offers,
// as the first node had them when it last started, or any where it runs.
const tiers = useTiers(
  () =>
    id
      ? (node.value?.accelerators ?? [])
      : (template.value?.published?.spec.resources.accelerators ?? []),
  () => location.value?.accelerators,
)
watch([tiers, volumeClasses], ([offered, classes]) => {
  const form = draft.value
  if (id || !form) return
  const wasClean = !dirty.value
  let changed = false
  if (offered.length && !offered.includes(form.accelerator)) {
    form.accelerator = offered[0]!
    changed = true
  }
  if (!classes.some(({ name }) => name === form.volume_class)) {
    form.volume_class = classes[0]?.name ?? ''
    changed = true
  }
  if (changed && wasClean) settle()
})
const resourceKeys = computed<ResourceKey[]>(() =>
  tiers.value.length ? ['cpu_m', 'memory_mb', 'gpu'] : ['cpu_m', 'memory_mb'],
)

// What the cluster's nodes hold now, counted as free while they change.
const held = computed(() => {
  const c = cluster.value
  const n = c?.desired === 'running' ? c.nodes.length : 0
  return {
    cpu_m: n * (c?.cpu_m ?? 0),
    memory_mb: n * (c?.memory_mb ?? 0),
    gpu: n * (c?.gpu ?? 0),
    accelerator: c?.accelerator ?? '',
  }
})
const size = computed(() => draft.value?.size ?? 0)
const free = computed(() =>
  freeEach(team.value?.usage, held.value, draft.value?.accelerator ?? '', size.value),
)
const added = computed(() => Math.max(size.value - (cluster.value?.nodes.length ?? 0), 0))
const removed = computed(() => cluster.value?.nodes.slice(size.value) ?? [])

// Whether its nodes hold compute once saved: only then does the team's quota bound them.
const running = computed(() => (id ? cluster.value?.desired === 'running' : !!draft.value?.start))
// On edit, allow non-growing edits even when the team is over quota.
const resourceMax = computed(() => {
  if (!running.value || !free.value) return undefined
  if (!id || !cluster.value) return free.value
  return {
    ...free.value,
    cpu_m: Math.max(cluster.value.cpu_m, free.value.cpu_m),
    memory_mb: Math.max(cluster.value.memory_mb, free.value.memory_mb),
    gpu: Math.max(cluster.value.gpu, free.value.gpu),
  }
})

// What the team holds once it is saved.
const projected = computed(() => {
  const usage = team.value?.usage
  const form = draft.value
  if (!usage || !form) return undefined
  const homes = id ? (node.value ? homeSize.value : 0) : (form.storage_mb ?? 0)
  return projectUsage(
    usage,
    held.value,
    {
      cpu_m: form.cpu_m ?? 0,
      memory_mb: form.memory_mb ?? 0,
      gpu: form.gpu ?? 0,
      accelerator: form.accelerator,
      storage_mb: homes,
    },
    size.value,
    id ? added.value : size.value,
    running.value,
  )
})
// The size of a node's home, as the first one's.
const { data: firstHome } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: { query: { workspace_id: firstNode.value, limit: 50 } },
  })),
  enabled: () => !!firstNode.value,
  select: (page) => page.items.find(({ auto_delete }) => auto_delete),
})
const homeSize = computed(() => firstHome.value?.size_mb ?? 0)

const sameMounts = (a: Schemas['Mount'][], b: Schemas['Mount'][]) =>
  JSON.stringify(normalizeMounts(a)) === JSON.stringify(normalizeMounts(b))
// What of a cluster that runs restarts its nodes, together.
const restarts = computed(() => {
  const c = cluster.value
  const form = draft.value
  return (
    !!c &&
    !!form &&
    c.desired === 'running' &&
    (form.cpu_m !== c.cpu_m ||
      form.memory_mb !== c.memory_mb ||
      (form.shm_mb ?? 0) !== c.shm_mb ||
      (tiers.value.length > 0 &&
        ((form.gpu ?? 0) !== c.gpu || form.accelerator !== c.accelerator)) ||
      !sameMounts(form.mounts, c.mounts))
  )
})

const submitDisabled = computed(
  () =>
    (!!id && !!cluster.value && !canAccess(cluster.value)) ||
    (!id &&
      (!draft.value?.template_id || !!templatePicker.error.value || noAcceptingWorkers.value)),
)
const mountValidationError = ref(false)
watch(
  () => draft.value?.mounts,
  (mounts) => {
    if (mountValidationError.value && mounts && !hasIncompleteMounts(mounts)) {
      mountValidationError.value = false
    }
  },
  { deep: true },
)

async function change(c: Schemas['ClusterOut'], form: Draft) {
  const devices = tiers.value.length ? (form.gpu ?? 0) : 0
  const idleTimeout =
    form.idle_minutes === null ? idle.value?.default_s : Math.round(form.idle_minutes * 60)
  await unwrap(
    api.PATCH('/v1/clusters/{cluster_id}', {
      params: { path: { cluster_id: c.id } },
      body: {
        name: form.name,
        description: form.description,
        size: form.size,
        cpu_m: form.cpu_m,
        memory_mb: form.memory_mb,
        shm_mb: form.shm_mb ?? 0,
        gpu: devices,
        accelerator: devices ? form.accelerator : '',
        idle_timeout_s: idleTimeout,
        auto_upgrade: form.auto_upgrade,
        mounts: sameMounts(form.mounts, c.mounts) ? undefined : normalizeMounts(form.mounts),
      },
    }),
  )
}

let createdClusterId = ''
const save = useAction(
  async () => {
    const form = draft.value!
    if (cluster.value) return change(cluster.value, form)
    const devices = tiers.value.length ? (form.gpu ?? 0) : 0
    const created = await unwrap(
      api.POST('/v1/clusters', {
        body: {
          name: form.name,
          description: form.description,
          template_id: form.template_id,
          team_id: form.team_id,
          size: form.size ?? 2,
          cpu_m: form.cpu_m,
          memory_mb: form.memory_mb,
          shm_mb: form.shm_mb ?? 0,
          gpu: devices,
          accelerator: devices ? form.accelerator : '',
          storage_mb: template.value?.published?.spec.home ? form.storage_mb : undefined,
          volume_class: form.volume_class,
          worker_id: volumeWorker.value || !form.worker_id ? undefined : form.worker_id,
          mounts: normalizeMounts(form.mounts),
          extensions: form.extensions,
          idle_timeout_s:
            form.idle_minutes === null ? undefined : Math.round(form.idle_minutes * 60),
          start: form.start,
        },
      }),
    )
    createdClusterId = created.id
    if (!everyone.value && created.team_id && created.team_id !== current.value?.id) {
      selectTeam(created.team_id)
    }
    return created
  },
  {
    invalidate: ['clusters', 'workspaces', 'teams', 'volumes'],
    success: () =>
      t(id ? 'modules.cluster.saved' : 'modules.cluster.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push({
        name: 'clusters',
        query: id ? { c: id } : createdClusterId ? { c: createdClusterId } : {},
      })
    },
  },
)
const saveErrors = computed(() => fieldErrors(save.error.value))

// Nodes removed go with their homes: that is asked first.
async function submit() {
  if (submitDisabled.value || !draft.value) return
  if (hasIncompleteMounts(draft.value.mounts)) {
    mountValidationError.value = true
    return
  }
  const c = cluster.value
  if (c && removed.value.length) {
    const confirmed = await confirm({
      title: t('modules.cluster.shrinkTitle', { name: c.name }),
      body: t('modules.cluster.shrinkBody', {
        nodes: removed.value.map(({ name }) => name).join(', '),
      }),
      action: t('common.delete'),
    })
    if (!confirmed) return
  }
  save.mutate()
}
</script>

<template>
  <FormPage
    :title="
      id ? t('modules.cluster.edit', { name: cluster?.name ?? '' }) : t('modules.cluster.create')
    "
    :back="{ name: 'clusters', query: id ? { c: id } : {} }"
    :back-label="t('modules.cluster.title')"
    :action="id ? t('common.save') : t('modules.cluster.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :disabled="submitDisabled"
    :error="loadError"
    :retry="retryLoad"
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

      <p
        v-if="restarts"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
        role="note"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('modules.cluster.restartNote') }}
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
        <FormField
          :label="t('modules.cluster.size')"
          :error="saveErrors.size"
          :hint="
            removed.length
              ? t('modules.cluster.shrinkHint', {
                  nodes: removed.map(({ name }) => name).join(', '),
                })
              : id && added
                ? t('modules.cluster.growHint', { count: added })
                : configuredMaxSize
                  ? t('modules.cluster.sizeHintMax', { max: configuredMaxSize })
                  : t('modules.cluster.sizeHint')
          "
        >
          <Input v-model="draft.size" type="number" min="2" :max="maxSize" step="1" required />
        </FormField>
        <WorkerField v-if="!id" v-model="draft.worker_id" :fixed="volumeWorker" />
      </FormSection>

      <FormSection :title="t('modules.cluster.perNode')">
        <FormField
          v-if="tiers.length > 1"
          :label="t('workspace.tier')"
          :hint="
            tierDescription(draft.accelerator)
              ? `${tierDescription(draft.accelerator)} · ${t('workspace.tierHint')}`
              : t('workspace.tierHint')
          "
        >
          <OptionSelect
            v-model="draft.accelerator"
            :options="tiers.map((tier) => ({ value: tier, label: tierLabel(tier) }))"
          />
        </FormField>
        <ResourceFields
          v-model="draft"
          :keys="resourceKeys"
          :min="workspaceFloor"
          :max="resourceMax"
          :labels="
            tiers.length === 1
              ? { gpu: `${t('resources.gpu')} · ${tierTitle(tiers[0]!)}` }
              : undefined
          "
        />
        <ResourceFields
          v-model="draft"
          :keys="['shm_mb']"
          :max="{ shm_mb: draft.memory_mb }"
          :labels="{ shm_mb: t('workspace.shm') }"
        />
        <p class="text-muted-foreground text-xs">{{ t('workspace.shmHint') }}</p>
      </FormSection>

      <FormSection
        v-if="!id && template?.published?.spec.home"
        :title="t('resources.storage_mb')"
        :hint="t('modules.cluster.storageHint')"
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
        v-if="meta?.worker.volume_classes.some(({ shared }) => shared)"
        :title="t('modules.cluster.shared')"
        :hint="t('modules.cluster.sharedHint')"
      >
        <MountsEditor
          v-model="draft.mounts"
          :volumes="mountableVolumes"
          :team="teamId"
          :worker="where"
          :show-errors="mountValidationError"
          server-search
          :has-more="reachable.hasMore.value"
          :loading="reachable.loading.value"
          :error="reachable.error.value"
          @search="(q) => (reachable.search.value = q)"
          @load-more="reachable.loadMore"
          @retry="reachable.refetch()"
        />
      </FormSection>

      <ModuleSlot
        v-if="!id"
        :extensions="draft.extensions"
        name="workspace.form"
        :template="template"
        :team="draft.team_id"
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
          v-if="id && node?.template_id"
          :label="t('workspace.autoUpgrade')"
          :hint="
            node.required_revision
              ? t('workspace.revisionRequired', { revision: node.required_revision })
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
  </FormPage>
</template>
