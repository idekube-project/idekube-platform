<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import TemplateSummary from '@/components/TemplateSummary.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import WorkerField from '@/components/WorkerField.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import RadioCards from '@/components/common/RadioCards.vue'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useTeam, useTeamDetail } from '@/composables/team'
import { boundWorker, mountable } from '@/lib/volumes'

const { t } = useI18n()
const router = useRouter()
// With an id, the form changes that cluster; without, it creates one.
const id = useRoute().params.id as string | undefined
const { current } = useTeam()
const { data: cluster } = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}', () => ({ params: { path: { cluster_id: id! } } })),
  enabled: !!id,
})
const { data: meta } = useQuery(metaQuery)
const { data: templates } = useQuery({
  ...apiQuery('/v1/templates', () => ({ params: { query: { scope: 'usable', limit: 100 } } })),
  select: (page) => page.items.filter((template) => template.published),
})

type Amount = number | null
interface Draft {
  team_id: string
  template_id: string
  name: string
  size: Amount
  cpu_m: Amount
  memory_mb: Amount
  storage_mb: Amount
  worker_id: string
  shared: Schemas['Mount']
  idle_minutes: Amount
  start: boolean
}
const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (id) {
    const c = cluster.value
    return (
      c && {
        team_id: c.team_id,
        template_id: '',
        name: c.name,
        size: c.nodes.length,
        cpu_m: c.cpu_m,
        memory_mb: c.memory_mb,
        storage_mb: null,
        worker_id: c.worker_id,
        shared: { ...(c.shared ?? { volume_id: '', mount_path: '/shared', read_only: false }) },
        idle_minutes: c.idle_timeout_s / 60,
        start: false,
      }
    )
  }
  return (
    templates.value &&
    current.value && {
      team_id: current.value.id,
      template_id: templates.value[0]?.id ?? '',
      name: '',
      size: 2,
      cpu_m: null,
      memory_mb: null,
      storage_mb: null,
      worker_id: '',
      shared: { volume_id: '', mount_path: '/shared', read_only: false },
      idle_minutes: null,
      start: true,
    }
  )
})
const template = computed(() => templates.value?.find(({ id }) => id === draft.value?.template_id))
// Each node takes the template's resources unless changed.
watch(template, (chosen) => {
  const resources = chosen?.published?.spec.resources
  if (!draft.value || !resources) return
  Object.assign(draft.value, {
    cpu_m: resources.cpu_m,
    memory_mb: resources.memory_mb,
    storage_mb: chosen.published?.spec.home ? resources.storage_mb : null,
  })
})

const { data: team } = useTeamDetail(() => draft.value?.team_id)
const { data: teamVolumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: { query: { team_id: draft.value?.team_id, limit: 200 } },
  })),
  enabled: () => !!draft.value?.team_id,
  select: (page) => page.items.filter((volume) => volume.shared),
})
// A cluster stays on its worker; a new one goes where its shared volume is.
const volumeWorker = computed(
  () =>
    cluster.value?.worker_id ??
    boundWorker(teamVolumes.value ?? [], draft.value ? [draft.value.shared.volume_id] : []),
)
const sharedOptions = computed(() => [
  { value: '', label: t('modules.cluster.noShared') },
  ...(teamVolumes.value ?? [])
    .filter((volume) => mountable(volume, undefined, volumeWorker.value ?? draft.value?.worker_id))
    .map(({ id, name }) => ({ value: id, label: name })),
])

// What the team holds once every node runs.
const projected = computed(() => {
  const usage = team.value?.usage
  const form = draft.value
  if (!usage || !form) return undefined
  const n = form.size ?? 0
  const running = form.start ? n : 0
  return {
    quota: usage.quota,
    used: {
      ...usage.used,
      workspaces: usage.used.workspaces + n,
      cpu_m: usage.used.cpu_m + running * (form.cpu_m ?? 0),
      memory_mb: usage.used.memory_mb + running * (form.memory_mb ?? 0),
      storage_mb: usage.used.storage_mb + n * (form.storage_mb ?? 0),
    },
  }
})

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
      JSON.stringify(form.shared.volume_id ? form.shared : null) !==
        JSON.stringify(c.shared ?? null))
  )
})

async function change(c: Schemas['ClusterOut'], form: Draft) {
  const path = { params: { path: { cluster_id: c.id } } }
  await unwrap(
    api.PATCH('/v1/clusters/{cluster_id}', {
      ...path,
      body: {
        name: form.name,
        cpu_m: form.cpu_m,
        memory_mb: form.memory_mb,
        idle_timeout_s: Math.round((form.idle_minutes ?? 0) * 60),
      },
    }),
  )
  const shared = form.shared.volume_id ? form.shared : null
  if (JSON.stringify(shared) !== JSON.stringify(c.shared ?? null)) {
    await unwrap(api.PUT('/v1/clusters/{cluster_id}/shared', { ...path, body: { shared } }))
  }
}

const save = useAction(
  async () => {
    const form = draft.value!
    if (cluster.value) return change(cluster.value, form)
    await unwrap(
      api.POST('/v1/clusters', {
        body: {
          name: form.name,
          template_id: form.template_id,
          team_id: form.team_id,
          size: form.size ?? 2,
          cpu_m: form.cpu_m,
          memory_mb: form.memory_mb,
          storage_mb: form.storage_mb,
          worker_id: volumeWorker.value || !form.worker_id ? undefined : form.worker_id,
          shared: form.shared.volume_id ? form.shared : undefined,
          idle_timeout_s:
            form.idle_minutes === null ? undefined : Math.round(form.idle_minutes * 60),
          start: form.start,
        },
      }),
    )
  },
  {
    invalidate: ['clusters', 'workspaces', 'teams', 'volumes'],
    success: () =>
      t(id ? 'modules.cluster.saved' : 'modules.cluster.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push({ name: 'clusters', query: id ? { c: id } : {} })
    },
  },
)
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
    @submit="save.mutate()"
  >
    <template v-if="draft">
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
          <TemplateSummary v-if="item.published" :spec="item.published.spec" />
        </RadioCards>
      </FormSection>

      <FormSection :title="t('form.basics')">
        <TeamField v-if="!id" v-model="draft.team_id" />
        <FormField :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="64" autocomplete="off" />
        </FormField>
        <template v-if="!id">
          <FormField :label="t('modules.cluster.size')" :hint="t('modules.cluster.sizeHint')">
            <Input v-model="draft.size" type="number" min="2" max="64" step="1" required />
          </FormField>
          <WorkerField v-model="draft.worker_id" :fixed="volumeWorker" />
        </template>
      </FormSection>

      <FormSection :title="t('modules.cluster.perNode')">
        <ResourceFields v-model="draft" :keys="['cpu_m', 'memory_mb']" />
        <ResourceFields
          v-if="!id && template?.published?.spec.home"
          v-model="draft"
          :keys="['storage_mb']"
          :min="{ storage_mb: 128 }"
          :labels="{ storage_mb: t('workspace.homeSize') }"
        />
      </FormSection>

      <FormSection
        v-if="meta?.worker.volume_classes.some(({ shared }) => shared)"
        :title="t('modules.cluster.shared')"
        :hint="t('modules.cluster.sharedHint')"
      >
        <OptionSelect
          v-model="draft.shared.volume_id"
          :aria-label="t('modules.cluster.shared')"
          :options="sharedOptions"
        />
        <div v-if="draft.shared.volume_id" class="flex items-center gap-2">
          <Input
            v-model="draft.shared.mount_path"
            required
            pattern="/\S*"
            class="flex-1 font-mono"
            :aria-label="t('volume.mountPath')"
          />
          <label class="flex items-center gap-2 text-[13px]">
            <Switch v-model="draft.shared.read_only" />{{ t('volume.readOnly') }}
          </label>
        </div>
      </FormSection>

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
      </FormSection>
    </template>

    <template #aside>
      <p v-if="restarts" class="bg-warning/10 text-warning rounded-lg p-3">
        {{ t('modules.cluster.restartNote') }}
      </p>
      <div v-else-if="!id && projected">
        <h3 class="text-muted-foreground mb-3 text-xs">{{ t('usage.afterCreate') }}</h3>
        <UsageMeters :usage="projected" />
      </div>
    </template>
  </FormPage>
</template>
