<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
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
const { current } = useTeam()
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
const { draft, dirty, settle } = useDraft<Draft>(
  () =>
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
    },
)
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
const volumeWorker = computed(() =>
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

const save = useAction(
  () => {
    const form = draft.value!
    return unwrap(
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
    success: () => t('modules.cluster.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push({ name: 'clusters' })
    },
  },
)
</script>

<template>
  <FormPage
    :title="t('modules.cluster.create')"
    :back="{ name: 'clusters' }"
    :back-label="t('modules.cluster.title')"
    :action="t('modules.cluster.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <FormSection :title="t('workspace.template')">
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
        <TeamField v-model="draft.team_id" />
        <FormField :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="64" autocomplete="off" />
        </FormField>
        <FormField :label="t('modules.cluster.size')" :hint="t('modules.cluster.sizeHint')">
          <Input v-model="draft.size" type="number" min="2" max="64" step="1" required />
        </FormField>
        <WorkerField v-model="draft.worker_id" :fixed="volumeWorker" />
      </FormSection>

      <FormSection :title="t('modules.cluster.perNode')">
        <ResourceFields v-model="draft" :keys="['cpu_m', 'memory_mb']" />
        <ResourceFields
          v-if="template?.published?.spec.home"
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
        <label class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('workspace.startNow') }}</span>
          <Switch v-model="draft.start" />
        </label>
      </FormSection>
    </template>

    <template #aside>
      <div v-if="projected">
        <h3 class="text-muted-foreground mb-3 text-xs">{{ t('usage.afterCreate') }}</h3>
        <UsageMeters :usage="projected" />
      </div>
    </template>
  </FormPage>
</template>
