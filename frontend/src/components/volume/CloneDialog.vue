<script setup lang="ts">
import { CircleAlert } from 'lucide-vue-next'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { atLeast, useTeam, useTeamDetail } from '@/composables/team'

// A new volume on the same worker, filled with a copy of one: of the
// cloner's team, or one shared with it.
const volume = defineModel<Schemas['VolumeOut'] | undefined>({ required: true })
const { t } = useI18n()
const { current, creatable } = useTeam()
const defaultTeam = computed(() =>
  atLeast(current.value?.my_role, 'member')
    ? current.value
    : (creatable.value.find((team) => team.personal) ?? creatable.value[0]),
)
const form = reactive({ name: '', team_id: '', storage_mb: 0 as number | null })
const minSize = (v?: Schemas['VolumeOut']) => Math.max(v?.size_mb ?? 0, v?.capacity_mb ?? 0, 64)
watch(volume, (from) => {
  if (from)
    Object.assign(form, {
      name: t('volume.clone.name', { name: from.name }),
      team_id: defaultTeam.value?.id ?? '',
      storage_mb: minSize(from),
    })
})

const { data: team } = useTeamDetail(() => (volume.value ? form.team_id : undefined))
const usage = computed(() => team.value?.usage)
const freeStorage = computed(() =>
  usage.value ? usage.value.quota.storage_mb - usage.value.used.storage_mb : undefined,
)
const projected = computed(() => {
  if (!usage.value) return undefined
  return {
    quota: usage.value.quota,
    used: {
      ...usage.value.used,
      storage_mb: usage.value.used.storage_mb + (form.storage_mb ?? 0),
    },
  }
})
const creditFrozen = computed(() => team.value?.credit.state === 'frozen')
const quotaInsufficient = computed(
  () => freeStorage.value != null && freeStorage.value < minSize(volume.value),
)

const clone = useAction(
  () =>
    unwrap(
      api.POST('/v1/volumes/{volume_id}/clone', {
        params: { path: { volume_id: volume.value!.id } },
        body: { name: form.name, team_id: form.team_id, size_mb: form.storage_mb ?? undefined },
      }),
    ),
  {
    invalidate: ['volumes', 'teams'],
    success: () => t('volume.clone.started', { name: form.name }),
    done: () => (volume.value = undefined),
  },
)
</script>

<template>
  <FormDialog
    :open="!!volume"
    :title="t('volume.clone.title', { name: volume?.name ?? '' })"
    :description="t('volume.clone.hint')"
    :action="t('volume.clone.action')"
    :loading="clone.isPending.value"
    :disabled="!form.team_id || creditFrozen || quotaInsufficient"
    @update:open="(open: boolean) => open || (volume = undefined)"
    @submit="clone.mutate()"
  >
    <div
      v-if="creditFrozen"
      role="alert"
      class="bg-destructive/10 text-destructive flex items-start gap-2 rounded-lg p-3 text-xs"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <p>{{ t('team.creditState.frozen') }}</p>
    </div>
    <div
      v-else-if="quotaInsufficient"
      role="alert"
      class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-3 text-xs"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <p>{{ t('volume.clone.quotaInsufficient') }}</p>
    </div>
    <FormField :label="t('common.name')">
      <Input v-model="form.name" required maxlength="128" autocomplete="off" />
    </FormField>
    <TeamField v-model="form.team_id" />
    <ResourceFields
      v-model="form"
      :keys="['storage_mb']"
      :min="{ storage_mb: minSize(volume) }"
      :max="freeStorage != null ? { storage_mb: freeStorage } : undefined"
      :labels="{ storage_mb: t('volume.size') }"
    />
    <div v-if="projected" class="border-border bg-muted/30 rounded-lg border p-3">
      <h3 class="text-muted-foreground mb-2 text-xs">{{ t('usage.afterCreate') }}</h3>
      <UsageMeters :usage="projected" :only="['storage_mb']" />
    </div>
  </FormDialog>
</template>
