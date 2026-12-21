<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Coins, Gauge, Server } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, type Schemas, unwrap } from '@/api/client'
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
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import WorkerField from '@/components/WorkerField.vue'
import VolumeShares from '@/components/volume/VolumeShares.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { atLeast, useTeam, useTeamDetail, useTeamRoles } from '@/composables/team'
import { isVolumeOwner } from '@/composables/volumes'
import { fieldErrors } from '@/i18n/errors'
import { size } from '@/lib/format'
import { rules } from '@/lib/rules'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const { current: currentTeam, creatable, select: selectTeam, everyone } = useTeam()
const { roleOf } = useTeamRoles()
const id = route.params.id as string | undefined

const defaultTeam = computed(() =>
  atLeast(currentTeam.value?.my_role, 'member')
    ? currentTeam.value
    : (creatable.value.find((team) => team.personal) ?? creatable.value[0]),
)

const canAdopt = computed(() => !id && can('storage:manage'))
const mode = ref<'create' | 'external'>(
  !id && can('storage:manage') && route.query.mode === 'external' ? 'external' : 'create',
)
watch(canAdopt, (ok) => {
  if (ok && route.query.mode === 'external') mode.value = 'external'
})

const { data: meta, isFetched: metaSettled } = useQuery(metaQuery)
const {
  data: volume,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/volumes/{volume_id}', () => ({ params: { path: { volume_id: id ?? '' } } })),
  enabled: !!id,
})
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

const chosenTeam = ref('')
const teamId = computed(() =>
  id ? volume.value?.team_id : chosenTeam.value || defaultTeam.value?.id,
)
const { data: team, isFetched: teamSettled } = useTeamDetail(() => teamId.value)

const isExternal = computed(() => (id ? !!volume.value?.external : mode.value === 'external'))
const sharedTouched = ref(false)
const FLOOR_MB = 128
const DEFAULT_SIZE_MB = 10240

function defaultStorageMb(u?: Schemas['Usage']) {
  if (!u) return DEFAULT_SIZE_MB
  const freeMb = u.quota.storage_mb - u.used.storage_mb
  return Math.max(FLOOR_MB, Math.min(DEFAULT_SIZE_MB, freeMb))
}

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
    if (!metaSettled.value || !locationsFetched.value) return undefined
    if (!teamId.value || !teamSettled.value) return undefined
    const defaultClass = meta.value?.worker.volume_classes[0]
    const initialWorker = mode.value === 'external' ? (acceptingLocations.value[0]?.id ?? '') : ''
    return {
      team_id: teamId.value,
      name: '',
      storage_mb: defaultStorageMb(team.value?.usage),
      class: defaultClass?.name ?? '',
      worker_id: initialWorker,
      external_claim: '',
      shared: defaultClass?.shared ?? false,
    }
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

type TeamSyncState = { status: 'idle' } | { status: 'awaiting_team'; teamId: string }
const teamSync = ref<TeamSyncState>({ status: 'idle' })
watch(
  () => draft.value?.team_id,
  (next, previous) => {
    if (id || !next) return
    chosenTeam.value = next
    if (previous && next !== previous) teamSync.value = { status: 'awaiting_team', teamId: next }
  },
)
watch(
  () => draft.value?.storage_mb,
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
    draft.value.storage_mb = defaultStorageMb(detail.usage)
  },
)

// A chosen worker offers only some of the classes.
const classes = computed(() => {
  const there = locations.value?.find(({ id }) => id === draft.value?.worker_id)
  return (meta.value?.worker.volume_classes ?? []).filter(
    ({ name }) => !there || there.volume_classes.includes(name),
  )
})
watch(classes, (offered) => {
  if (!id && draft.value && !offered.some(({ name }) => name === draft.value!.class)) {
    const wasClean = !dirty.value
    draft.value.class = offered[0]?.name ?? ''
    if (wasClean) settle()
  }
})
watch(
  () => draft.value?.class,
  (chosen) => {
    if (id || !draft.value || sharedTouched.value) return
    const cls = classes.value.find(({ name }) => name === chosen)
    if (cls && draft.value.shared !== cls.shared) {
      const wasClean = !dirty.value
      draft.value.shared = cls.shared
      if (wasClean) settle()
    }
  },
)
watch(
  [mode, locations, draft],
  ([m, locs, d]) => {
    if (id || !d || m !== 'external' || d.worker_id) return
    const first = locs?.find(({ accepting }) => accepting)
    if (first) {
      const wasClean = !dirty.value
      d.worker_id = first.id
      if (wasClean) settle()
    }
  },
  { immediate: true },
)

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
const creditFrozen = computed(() => team.value?.credit.state === 'frozen')
const current = computed(() => volume.value?.size_mb ?? 0)
const projected = computed(() => {
  if (!usage.value || !draft.value) return undefined
  const { quota, used } = usage.value
  const storage_mb = used.storage_mb - current.value + (draft.value.storage_mb ?? 0)
  return { quota, used: { ...used, storage_mb } }
})
const freeStorage = computed(() =>
  usage.value
    ? usage.value.quota.storage_mb - usage.value.used.storage_mb + current.value
    : undefined,
)
// On edit in an over-quota team, allow non-growing edits / renames (max >= current).
const max = computed(() => {
  if (freeStorage.value == null) return undefined
  return { storage_mb: id ? Math.max(current.value, freeStorage.value) : freeStorage.value }
})
const storageQuotaLow = computed(
  () => !id && !isExternal.value && freeStorage.value != null && freeStorage.value < FLOOR_MB,
)

const fixed = computed(() => {
  const current = volume.value
  if (!id || !current) return undefined
  if (!meta.value?.worker.volume_classes.find(({ name }) => name === current.class)?.expandable)
    return t('volume.fixedSize')
  return current.resizable === false ? t('volume.resizeUnavailable') : undefined
})
const submitDisabled = computed(
  () =>
    !canManage.value ||
    noAcceptingWorkers.value ||
    (!id && !isExternal.value && creditFrozen.value) ||
    (!id && isExternal.value && (!draft.value?.worker_id || !draft.value?.external_claim.trim())),
)
const back = { name: 'volumes' }
const save = useAction(
  async () => {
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
    const created =
      mode.value === 'external'
        ? await unwrap(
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
        : await unwrap(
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
    if (!everyone.value && created.team_id && created.team_id !== currentTeam.value?.id) {
      selectTeam(created.team_id)
    }
    return created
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
const saveErrors = computed(() => fieldErrors(save.error.value))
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
    :disabled="submitDisabled"
    :error
    :retry="() => void refetch()"
    @submit="save.mutate()"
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
        v-if="!isExternal && creditFrozen && team"
        role="alert"
        class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>{{ t('team.creditState.frozen') }}</p>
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
        v-if="storageQuotaLow && team"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-2">
          <p>{{ t('workspace.quotaStorageLow') }}</p>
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
        <FormField :label="t('common.name')" :error="saveErrors.name">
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
            : (fixed ?? t('volume.growOnly'))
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
