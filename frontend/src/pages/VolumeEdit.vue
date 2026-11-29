<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { locationsQuery, metaQuery, apiQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import CheckedInput from '@/components/common/CheckedInput.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import Segmented from '@/components/common/Segmented.vue'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import WorkerField from '@/components/WorkerField.vue'
import VolumeShares from '@/components/volume/VolumeShares.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { useTeam, useTeamDetail, useTeamRoles } from '@/composables/team'
import { isVolumeOwner } from '@/composables/volumes'
import { size } from '@/lib/format'
import { rules } from '@/lib/rules'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const { current: currentTeam } = useTeam()
const { roleOf } = useTeamRoles()
const id = route.params.id as string | undefined

const canAdopt = computed(() => !id && can('storage:manage'))
const mode = ref<'create' | 'external'>(
  !id && can('storage:manage') && route.query.mode === 'external' ? 'external' : 'create',
)
watch(canAdopt, (ok) => {
  if (ok && route.query.mode === 'external') mode.value = 'external'
})

const { data: meta } = useQuery(metaQuery)
const { data: volume, error } = useQuery({
  ...apiQuery('/v1/volumes/{volume_id}', () => ({ params: { path: { volume_id: id ?? '' } } })),
  enabled: !!id,
})

const isExternal = computed(() => (id ? !!volume.value?.external : mode.value === 'external'))
const sharedTouched = ref(false)

interface Draft {
  team_id: string
  name: string
  storage_mb: number | null
  class: string
  worker_id: string
  external_claim: string
  shared: boolean
}
const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (!id) {
    const defaultClass = meta.value?.worker.volume_classes[0]
    return (
      currentTeam.value && {
        team_id: currentTeam.value.id,
        name: '',
        storage_mb: 10240,
        class: defaultClass?.name ?? '',
        worker_id: '',
        external_claim: '',
        shared: defaultClass?.shared ?? false,
      }
    )
  }
  return (
    volume.value && {
      team_id: volume.value.team_id,
      name: volume.value.name,
      storage_mb: volume.value.size_mb,
      class: volume.value.class,
      worker_id: volume.value.worker_id ?? '',
      external_claim: volume.value.external_claim ?? '',
      shared: volume.value.shared,
    }
  )
})

// A chosen worker offers only some of the classes.
const { data: locations } = useQuery(locationsQuery)
const classes = computed(() => {
  const there = locations.value?.find(({ id }) => id === draft.value?.worker_id)
  return (meta.value?.worker.volume_classes ?? []).filter(
    ({ name }) => !there || there.volume_classes.includes(name),
  )
})
watch(classes, (offered) => {
  if (!id && draft.value && !offered.some(({ name }) => name === draft.value!.class))
    draft.value.class = offered[0]?.name ?? ''
})
watch(
  () => draft.value?.class,
  (chosen) => {
    if (id || !draft.value || sharedTouched.value) return
    const cls = classes.value.find(({ name }) => name === chosen)
    if (cls) draft.value.shared = cls.shared
  },
)
watch(
  [mode, locations, draft],
  ([m, locs, d]) => {
    if (id || !d || m !== 'external' || d.worker_id) return
    const first = locs?.find(({ accepting }) => accepting)
    if (first) d.worker_id = first.id
  },
  { immediate: true },
)

const { data: team } = useTeamDetail(() => draft.value?.team_id)
const canManage = computed(
  () =>
    !id ||
    (!!volume.value &&
      isVolumeOwner(volume.value, {
        userId: me.value?.id,
        teamRole: team.value?.my_role ?? roleOf(volume.value.team_id),
        manageAll: can('storage:manage') || can('team:manage'),
      })),
)
const usage = computed(() => team.value?.usage)
const current = computed(() => volume.value?.size_mb ?? 0)
const projected = computed(() => {
  if (!usage.value || !draft.value) return undefined
  const { quota, used } = usage.value
  const storage_mb = used.storage_mb - current.value + (draft.value.storage_mb ?? 0)
  return { quota, used: { ...used, storage_mb } }
})
const max = computed(
  () =>
    usage.value && {
      storage_mb: usage.value.quota.storage_mb - usage.value.used.storage_mb + current.value,
    },
)

// Volumes of a class whose storage cannot grow keep their size.
const fixed = computed(
  () =>
    !!id &&
    !!volume.value &&
    !meta.value?.worker.volume_classes.find(({ name }) => name === volume.value!.class)?.expandable,
)
const back = { name: 'volumes' }
const save = useAction(
  () => {
    const {
      team_id,
      name,
      storage_mb,
      class: chosen,
      worker_id,
      external_claim,
      shared,
    } = draft.value!
    if (id) {
      const body =
        volume.value?.external || fixed.value || volume.value?.managed
          ? { name }
          : { name, size_mb: storage_mb! }
      return unwrap(
        api.PATCH('/v1/volumes/{volume_id}', { params: { path: { volume_id: id } }, body }),
      )
    }
    if (mode.value === 'external') {
      return unwrap(
        api.POST('/v1/volumes', {
          body: {
            name,
            team_id,
            worker_id,
            class: chosen || undefined,
            external_claim: external_claim.trim(),
            shared,
          },
        }),
      )
    }
    return unwrap(
      api.POST('/v1/volumes', {
        body: {
          name,
          size_mb: storage_mb!,
          class: chosen,
          team_id,
          worker_id: worker_id || undefined,
        },
      }),
    )
  },
  {
    invalidate: ['volumes', 'teams'],
    success: () =>
      t(id ? 'volume.saved' : isExternal.value ? 'volume.adopt.created' : 'volume.created', {
        name: draft.value!.name,
      }),
    done: () => {
      settle()
      router.push(back)
    },
  },
)
</script>

<template>
  <FormPage
    :title="
      id
        ? t('volume.editTitle', { name: volume?.name ?? '' })
        : t(isExternal ? 'volume.adopt.title' : 'volume.create')
    "
    :back
    :back-label="t('nav.volumes')"
    :action="id ? t('common.save') : t(isExternal ? 'volume.adopt.submit' : 'volume.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :disabled="
      !canManage || (!id && isExternal && (!draft?.worker_id || !draft?.external_claim.trim()))
    "
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <Segmented
        v-if="canAdopt"
        :model-value="mode"
        :label="t('volume.adopt.mode')"
        :options="[
          { value: 'create', label: t('volume.adopt.modeCreate') },
          { value: 'external', label: t('volume.adopt.modeExternal') },
        ]"
        @update:model-value="(value) => (mode = value === 'external' ? 'external' : 'create')"
      />
      <FormSection :title="t('form.basics')">
        <TeamField v-if="!id" v-model="draft.team_id" />
        <FormField :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="128" autocomplete="off" />
        </FormField>
        <WorkerField
          v-if="!id"
          v-model="draft.worker_id"
          :deferred="!isExternal"
          :required="isExternal"
        />
      </FormSection>
      <FormSection
        v-if="!id && isExternal"
        :title="t('volume.adopt.pvcSection')"
        :hint="t('volume.adopt.pvcSectionHint')"
      >
        <FormField :label="t('volume.adopt.claimName')" :hint="t('volume.adopt.claimNameHint')">
          <CheckedInput
            v-model="draft.external_claim"
            required
            :rule="rules.claimName"
            placeholder="pvc-assets"
            autocomplete="off"
          />
        </FormField>
        <FormField :label="t('volume.adopt.shared')" :hint="t('volume.adopt.sharedHint')">
          <Switch
            :model-value="draft.shared"
            @update:model-value="
              (value: boolean) => {
                sharedTouched = true
                draft!.shared = value
              }
            "
          />
        </FormField>
        <FormField v-if="classes.length > 1" :label="t('volume.class')">
          <OptionSelect
            v-model="draft.class"
            :options="classes.map(({ name, title }) => ({ value: name, label: title }))"
          />
        </FormField>
      </FormSection>
      <FormSection
        v-else-if="id && volume?.external"
        :title="t('volume.adopt.infoTitle')"
        :hint="t('volume.adopt.infoHint')"
      >
        <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
          <div v-if="volume.external_claim">
            <dt class="text-muted-foreground text-xs">{{ t('volume.adopt.claimName') }}</dt>
            <dd class="mt-0.5 font-mono">{{ volume.external_claim }}</dd>
          </div>
          <div>
            <dt class="text-muted-foreground text-xs">{{ t('volume.adopt.observedCapacity') }}</dt>
            <dd class="mt-0.5 tabular-nums">
              {{ volume.capacity_mb ? size(volume.capacity_mb, locale) : '—' }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground text-xs">{{ t('volume.adopt.accessMode') }}</dt>
            <dd class="mt-0.5">
              {{ volume.shared ? t('volume.adopt.rwx') : t('volume.adopt.rwo') }}
            </dd>
          </div>
        </dl>
      </FormSection>
      <FormSection
        v-else
        :title="t('volume.capacity')"
        :hint="
          volume?.managed
            ? t('volume.managed', { name: volume.managed.name })
            : t(fixed ? 'volume.fixedSize' : 'volume.growOnly')
        "
      >
        <ResourceFields
          v-if="!fixed && !volume?.managed"
          v-model="draft"
          :keys="['storage_mb']"
          :max="max || undefined"
          :min="{ storage_mb: id ? current : 128 }"
          :labels="{ storage_mb: t('volume.size') }"
        />
        <FormField v-if="!id && classes.length > 1" :label="t('volume.class')">
          <OptionSelect
            v-model="draft.class"
            :options="classes.map(({ name, title }) => ({ value: name, label: title }))"
          />
        </FormField>
      </FormSection>
      <FormSection
        v-if="volume && canManage"
        :title="t('volume.share.title')"
        :hint="t('volume.share.hint')"
      >
        <VolumeShares :volume />
      </FormSection>
      <FormSection v-if="volume?.mounts.length" :title="t('volume.mountedBy')">
        <ul class="border-border divide-border divide-y rounded-lg border">
          <li
            v-for="mount in volume.mounts"
            :key="`${mount.workspace_id}:${mount.mount_path}`"
            class="flex items-center gap-3 px-3 py-2"
          >
            <RouterLink
              :to="{ name: 'workspaces', query: { ws: mount.workspace_id } }"
              class="hover:text-primary min-w-0 flex-1 truncate font-medium hover:underline"
              >{{ mount.workspace_name }}</RouterLink
            >
            <Badge v-if="mount.read_only" variant="muted">{{ t('volume.readOnly') }}</Badge>
            <div class="text-muted-foreground text-right font-mono text-xs">
              <span>{{ mount.mount_path }}</span>
              <span v-if="mount.sub_path" class="block">
                {{ t('volume.subPathValue', { path: mount.sub_path }) }}
              </span>
            </div>
          </li>
        </ul>
      </FormSection>
    </template>

    <template #aside>
      <div v-if="projected && !isExternal">
        <h3 class="text-muted-foreground mb-3 text-xs">
          {{ t(id ? 'usage.afterSave' : 'usage.afterCreate') }}
        </h3>
        <UsageMeters :usage="projected" :only="['storage_mb']" />
      </div>
    </template>
  </FormPage>
</template>
