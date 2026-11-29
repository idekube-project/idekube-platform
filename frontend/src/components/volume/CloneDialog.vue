<script setup lang="ts">
import { reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import TeamField from '@/components/TeamField.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useTeam } from '@/composables/team'

// A new volume on the same worker, filled with a copy of one: of the
// cloner's team, or one shared with it.
const volume = defineModel<Schemas['VolumeOut'] | undefined>({ required: true })
const { t } = useI18n()
const { current } = useTeam()
const form = reactive({ name: '', team_id: '', storage_mb: 0 as number | null })
const minSize = (v?: Schemas['VolumeOut']) => Math.max(v?.size_mb ?? 0, v?.capacity_mb ?? 0, 64)
watch(volume, (from) => {
  if (from)
    Object.assign(form, {
      name: t('volume.clone.name', { name: from.name }),
      team_id: current.value?.id ?? '',
      storage_mb: minSize(from),
    })
})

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
    @update:open="(open: boolean) => open || (volume = undefined)"
    @submit="clone.mutate()"
  >
    <FormField :label="t('common.name')">
      <Input v-model="form.name" required maxlength="128" autocomplete="off" />
    </FormField>
    <TeamField v-model="form.team_id" />
    <ResourceFields
      v-model="form"
      :keys="['storage_mb']"
      :min="{ storage_mb: minSize(volume) }"
      :labels="{ storage_mb: t('volume.size') }"
    />
  </FormDialog>
</template>
