<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { locationsQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { reportBatch, useAction } from '@/composables/action'
import { toast } from '@/composables/toast'

type Volume = Schemas['VolumeOut']

const volumes = defineModel<Volume[]>({ required: true })
const props = defineProps<{ batch?: boolean }>()
const emit = defineEmits<{ restored: [failed: string[]] }>()

const { t } = useI18n()
const { data: locations } = useQuery(locationsQuery)

const single = computed(() => (volumes.value.length === 1 ? volumes.value[0] : undefined))
const workerId = ref('')

// Online workers supporting every volume's class; a cordoned worker is only
// eligible for volumes already on it.
const eligible = computed(() =>
  (locations.value ?? []).filter(
    (loc) =>
      loc.online &&
      volumes.value.every(
        (volume) =>
          (loc.accepting || loc.id === volume.worker_id) &&
          loc.volume_classes.includes(volume.class),
      ),
  ),
)

const options = computed(() =>
  eligible.value.map((loc) => ({
    value: loc.id,
    label:
      single.value?.worker_id === loc.id
        ? t('volume.archives.currentWorker', { title: loc.title })
        : loc.title,
  })),
)

const willDetach = computed(
  () =>
    !!workerId.value &&
    volumes.value.some((volume) => volume.mounts.length > 0 && volume.worker_id !== workerId.value),
)

watch(
  [volumes, eligible],
  ([vols, locs]) => {
    if (!vols.length) {
      workerId.value = ''
      return
    }
    if (locs.some((loc) => loc.id === workerId.value)) return
    const current = vols[0]?.worker_id
    const shared = current && vols.every((volume) => volume.worker_id === current)
    if (shared && locs.some((loc) => loc.id === current)) {
      workerId.value = current
      return
    }
    workerId.value = locs[0]?.id ?? ''
  },
  { immediate: true },
)

const nameOf = (id: string) => volumes.value.find((volume) => volume.id === id)?.name ?? id

const restore = useAction(
  async () => {
    const target = workerId.value || undefined
    if (!props.batch && single.value) {
      const name = single.value.name
      await unwrap(
        api.POST('/v1/volumes/{volume_id}/restore', {
          params: { path: { volume_id: single.value.id } },
          body: target ? { worker_id: target } : {},
        }),
      )
      toast.success(t('volume.archives.restored', { name }))
      emit('restored', [])
      return
    }
    const result = await unwrap(
      api.POST('/v1/volumes/batch', {
        body: {
          ids: volumes.value.map((volume) => volume.id),
          action: 'restore',
          worker_id: target,
        },
      }),
    )
    reportBatch(result, 'volume.restore', nameOf)
    emit('restored', Object.keys(result.failed))
  },
  {
    invalidate: ['volumes', 'teams'],
    done: () => {
      volumes.value = []
    },
  },
)

function submit() {
  if (!workerId.value || !volumes.value.length) return
  restore.mutate()
}
</script>

<template>
  <FormDialog
    :open="volumes.length > 0"
    :title="
      !batch && single
        ? t('volume.archives.restoreTitle', { name: single.name })
        : t('volume.archives.restoreManyTitle', volumes.length)
    "
    :description="t('volume.archives.restoreHint')"
    :action="t('volume.archives.restore')"
    :loading="restore.isPending.value"
    :disabled="!workerId || !eligible.length"
    @update:open="(open: boolean) => open || (volumes = [])"
    @submit="submit"
  >
    <FormField
      :label="t('volume.archives.restoreTarget')"
      :hint="t('volume.archives.restoreTargetHint')"
    >
      <OptionSelect
        v-if="options.length"
        v-model="workerId"
        :options
        :placeholder="t('volume.archives.restorePickWorker')"
      />
      <p v-else class="text-destructive text-sm">{{ t('volume.archives.restoreNoWorkers') }}</p>
    </FormField>
    <p
      v-if="willDetach"
      class="border-warning/40 bg-warning/10 text-warning rounded-md border px-3 py-2 text-sm"
    >
      {{ t('volume.archives.restoreDetachWarning') }}
    </p>
  </FormDialog>
</template>
