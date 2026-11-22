<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { TriangleAlert } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, type Schemas, unwrap } from '@/api/client'
import { locationsQuery, metaQuery, apiQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import MountsEditor from '@/components/MountsEditor.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import ResourceFields, { type ResourceKey } from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import WorkerField from '@/components/WorkerField.vue'
import TemplateSummary from '@/components/TemplateSummary.vue'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import RadioCards from '@/components/common/RadioCards.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useTeam, useTeamDetail } from '@/composables/team'
import { boundWorker, mountable } from '@/lib/volumes'

const { t, locale } = useI18n()
const { title: tierTitle } = useAccelerators()
const route = useRoute()
const router = useRouter()
const { current: currentTeam } = useTeam()
const id = route.params.id as string | undefined

const { data: meta } = useQuery(metaQuery)
const { data: workspace, error } = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}', () => ({
    params: { path: { workspace_id: id ?? '' } },
  })),
  enabled: !!id,
})
const { data: templates } = useQuery({
  ...apiQuery('/v1/templates', () => ({ params: { query: { scope: 'usable', limit: 100 } } })),
  select: (page) => page.items.filter((template) => template.published),
  enabled: !id,
})

const chosenTeam = ref('')
const teamId = computed(() =>
  id ? workspace.value?.team_id : chosenTeam.value || currentTeam.value?.id,
)
const { data: team, isFetched: usageSettled } = useTeamDetail(() => teamId.value)
const usage = computed(() => team.value?.usage)
const usageWanted = computed(() => !!teamId.value)

const held = computed(() => {
  const running = workspace.value?.desired === 'running' ? workspace.value : undefined
  return {
    cpu_m: running?.cpu_m ?? 0,
    memory_mb: running?.memory_mb ?? 0,
    gpu: running?.gpu ?? 0,
    accelerator: running?.accelerator ?? '',
  }
})
// What the team has left of each dimension, counting what this workspace holds as free.
function freeOf(tier: string) {
  if (!usage.value) return undefined
  const { quota, used } = usage.value
  const tierLimit = quota.accelerators?.[tier]
  const tierFree =
    tierLimit === undefined
      ? Infinity
      : tierLimit -
        (used.accelerators?.[tier] ?? 0) +
        (held.value.accelerator === tier ? held.value.gpu : 0)
  return {
    cpu_m: quota.cpu_m - used.cpu_m + held.value.cpu_m,
    memory_mb: quota.memory_mb - used.memory_mb + held.value.memory_mb,
    gpu: Math.min(quota.gpu - used.gpu + held.value.gpu, tierFree),
    storage_mb: quota.storage_mb - used.storage_mb,
  }
}

type Template = NonNullable<typeof templates.value>[number]
type Amount = number | null
interface Draft {
  team_id: string
  template_id: string
  name: string
  description: string
  cpu_m: Amount
  memory_mb: Amount
  shm_mb: Amount
  gpu: Amount
  accelerator: string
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
function defaults(template?: Template) {
  const resources = template?.published?.spec.resources
  const wanted = { ...FALLBACK, ...resources }
  const free = freeOf(resources?.accelerator ?? '')
  const fit = (key: keyof typeof FALLBACK) => Math.min(wanted[key], free?.[key] ?? wanted[key])
  const memory = fit('memory_mb')
  return {
    cpu_m: fit('cpu_m'),
    memory_mb: memory,
    shm_mb: Math.min(resources?.shm_mb ?? 0, memory),
    gpu: fit('gpu'),
    accelerator: resources?.accelerator ?? '',
    storage_mb: fit('storage_mb'),
  }
}

const { data: teamVolumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({ params: { query: { team_id: teamId.value, limit: 200 } } })),
  select: (page) => page.items,
  enabled: () => !!teamId.value,
})
// What the workspace mounts now, as the form edits it.
const mounted = computed(() =>
  (teamVolumes.value ?? [])
    .flatMap(({ id: volume_id, mounts }) =>
      mounts
        .filter(({ workspace_id }) => workspace_id === id)
        .map(({ mount_path, read_only }) => ({ volume_id, mount_path, read_only })),
    )
    .sort((a, b) => a.mount_path.localeCompare(b.mount_path)),
)

const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (usageWanted.value && !usageSettled.value) return undefined
  if (!id) {
    const first =
      templates.value?.find(({ id }) => id === route.query.template) ?? templates.value?.[0]
    return templates.value && teamId.value
      ? {
          team_id: teamId.value,
          template_id: first?.id ?? '',
          name: '',
          description: '',
          ...defaults(first),
          volume_class: meta.value?.worker.volume_classes[0]?.name ?? '',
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
  return (
    ws &&
    teamVolumes.value && {
      team_id: ws.team_id,
      template_id: '',
      name: ws.name,
      description: ws.description,
      cpu_m: ws.cpu_m,
      memory_mb: ws.memory_mb,
      shm_mb: ws.shm_mb,
      gpu: ws.gpu,
      accelerator: ws.accelerator || (ws.accelerators[0] ?? ''),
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

const template = computed(() => templates.value?.find(({ id }) => id === draft.value?.template_id))
watch(
  () => draft.value?.template_id,
  (next, previous) => previous && next && Object.assign(draft.value!, defaults(template.value)),
)

// The volumes it mounts decide where it runs, so those on a worker must all be on one.
const volumeWorker = computed(() =>
  boundWorker(
    teamVolumes.value ?? [],
    (draft.value?.volumes ?? []).map(({ volume_id }) => volume_id),
  ),
)
// Where it runs, or will, when that is known.
const where = computed(() =>
  id ? workspace.value?.worker.id : (volumeWorker.value ?? draft.value?.worker_id),
)
const mountableVolumes = computed(() =>
  (teamVolumes.value ?? []).filter((volume) => mountable(volume, id, where.value)),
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
const tiers = computed<string[]>(() => {
  if (!id)
    return (template.value?.published?.spec.resources.accelerators ?? []).filter(
      (tier) => !location.value || location.value.accelerators.includes(tier),
    )
  const next = published.value?.published?.spec.resources.accelerators
  return workspace.value?.desired === 'stopped' && next
    ? next
    : (workspace.value?.accelerators ?? [])
})
const free = computed(() => freeOf(draft.value?.accelerator ?? ''))
watch([tiers, volumeClasses], ([offered, classes]) => {
  const form = draft.value
  if (id || !form) return
  if (offered.length && !offered.includes(form.accelerator)) form.accelerator = offered[0]!
  if (!classes.some(({ name }) => name === form.volume_class))
    form.volume_class = classes[0]?.name ?? ''
})
const resourceKeys = computed<ResourceKey[]>(() =>
  tiers.value.length ? ['cpu_m', 'memory_mb', 'gpu'] : ['cpu_m', 'memory_mb'],
)
const tierLabel = (tier: string) => {
  const price = meta.value?.team.prices[`gpu:${tier}`] ?? meta.value?.team.prices.gpu ?? 0
  return price
    ? t('workspace.tierPrice', { tier: tierTitle(tier), price: price.toLocaleString(locale.value) })
    : tierTitle(tier)
}

const projected = computed(() => {
  if (!usage.value || !draft.value) return undefined
  const { quota, used } = usage.value
  const form = draft.value
  const counts = id ? workspace.value?.desired === 'running' : form.start
  const running = (key: 'cpu_m' | 'memory_mb' | 'gpu') =>
    used[key] - held.value[key] + (counts ? (form[key] ?? 0) : 0)
  const devices = { ...used.accelerators }
  if (held.value.gpu)
    devices[held.value.accelerator] = (devices[held.value.accelerator] ?? 0) - held.value.gpu
  if (counts && form.gpu && form.accelerator)
    devices[form.accelerator] = (devices[form.accelerator] ?? 0) + form.gpu
  return {
    quota,
    used: {
      workspaces: used.workspaces + (id ? 0 : 1),
      cpu_m: running('cpu_m'),
      memory_mb: running('memory_mb'),
      gpu: running('gpu'),
      storage_mb: used.storage_mb + (id ? 0 : (form.storage_mb ?? 0)),
      accelerators: devices,
    },
  }
})

const back = computed(() => ({ name: 'workspaces', query: id ? { ws: id } : {} }))
const save = useAction(
  () => {
    const {
      team_id,
      template_id,
      start,
      storage_mb,
      idle_minutes,
      auto_upgrade,
      name,
      description,
      cpu_m,
      memory_mb,
      shm_mb,
      gpu,
      accelerator,
      volume_class,
      worker_id,
      volumes,
      extensions,
    } = draft.value!
    const devices = tiers.value.length ? (gpu ?? 0) : 0
    const body = {
      name,
      description,
      cpu_m,
      memory_mb,
      shm_mb: shm_mb ?? 0,
      gpu: devices,
      accelerator: devices ? accelerator : '',
      idle_timeout_s: idle_minutes === null ? null : Math.round(idle_minutes * 60),
    }
    const wanted = volumes.filter(({ volume_id }) => volume_id)
    return id
      ? unwrap(
          api.PATCH('/v1/workspaces/{workspace_id}', {
            params: { path: { workspace_id: id } },
            body: {
              ...body,
              idle_timeout_s: body.idle_timeout_s ?? meta.value?.workspace.idle_timeout_s,
              auto_upgrade,
            },
          }),
        ).then((saved) =>
          JSON.stringify(wanted) === JSON.stringify(mounted.value)
            ? saved
            : unwrap(
                api.PUT('/v1/workspaces/{workspace_id}/mounts', {
                  params: { path: { workspace_id: id } },
                  body: { mounts: wanted },
                }),
              ),
        )
      : unwrap(
          api.POST('/v1/workspaces', {
            body: {
              ...body,
              team_id,
              template_id,
              start,
              storage_mb,
              volume_class,
              worker_id: volumeWorker.value || !worker_id ? undefined : worker_id,
              volumes: wanted,
              extensions,
            },
          }),
        )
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
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <p
        v-if="workspace?.desired === 'running'"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('workspace.restartNote') }}
      </p>

      <FormSection v-if="!id" :title="t('workspace.template')">
        <p v-if="!templates?.length" class="text-muted-foreground">
          {{ t('workspace.noTemplates') }}
        </p>
        <RadioCards
          v-slot="{ option: item }"
          v-model="draft.template_id"
          :options="templates ?? []"
          :label="t('workspace.template')"
        >
          <span class="block font-medium">{{ item.name }}</span>
          <span
            v-if="item.published?.spec.description"
            class="text-muted-foreground mt-0.5 mb-2 block"
            >{{ item.published.spec.description }}</span
          >
          <TemplateSummary v-if="item.published" :spec="item.published.spec" />
        </RadioCards>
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
        <FormField
          v-if="tiers.length > 1"
          :label="t('workspace.tier')"
          :hint="t('workspace.tierHint')"
        >
          <OptionSelect
            v-model="draft.accelerator"
            :options="tiers.map((tier) => ({ value: tier, label: tierLabel(tier) }))"
          />
        </FormField>
        <ResourceFields
          v-model="draft"
          :keys="resourceKeys"
          :max="free"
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
        <MountsEditor v-model="draft.volumes" :volumes="mountableVolumes" />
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
        <FormField :label="t('workspace.idleTimeout')" :hint="t('workspace.idleHintCreate')">
          <Input
            v-model="draft.idle_minutes"
            type="number"
            min="0"
            step="1"
            :placeholder="String((meta?.workspace.idle_timeout_s ?? 0) / 60)"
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
  </FormPage>
</template>
