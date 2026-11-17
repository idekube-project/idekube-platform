<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { metaQuery, usageQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields from '@/components/ResourceFields.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { me } = useMe()
const id = route.params.id as string | undefined

const { data: meta } = useQuery(metaQuery)
const { data: usage } = useQuery(usageQuery)
const { data: volume, error } = useQuery({
  queryKey: ['volumes', 'detail', id],
  queryFn: () =>
    unwrap(api.GET('/v1/volumes/{volume_id}', { params: { path: { volume_id: id! } } })),
  enabled: !!id,
})

interface Draft {
  name: string
  storage_mb: number | null
  storage_class: string
}
const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (!id) return { name: '', storage_mb: 10240, storage_class: '' }
  return (
    volume.value && {
      name: volume.value.name,
      storage_mb: volume.value.size_mb,
      storage_class: volume.value.storage_class,
    }
  )
})

const current = computed(() => volume.value?.size_mb ?? 0)
const mine = computed(() => !volume.value || volume.value.owner_id === me.value?.id)
const projected = computed(() => {
  if (!usage.value || !draft.value || !mine.value) return undefined
  const { quota, used } = usage.value
  const storage_mb = used.storage_mb - current.value + (draft.value.storage_mb ?? 0)
  return { quota, used: { ...used, storage_mb } }
})
const max = computed(
  () =>
    usage.value &&
    mine.value && {
      storage_mb: usage.value.quota.storage_mb - usage.value.used.storage_mb + current.value,
    },
)

const back = { name: 'volumes' }
const save = useAction(
  () => {
    const { name, storage_mb, storage_class } = draft.value!
    const body = { name, size_mb: storage_mb! }
    return id
      ? unwrap(api.PATCH('/v1/volumes/{volume_id}', { params: { path: { volume_id: id } }, body }))
      : unwrap(api.POST('/v1/volumes', { body: { ...body, storage_class } }))
  },
  {
    invalidate: ['volumes', 'usage'],
    success: () => t(id ? 'volume.saved' : 'volume.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push(back)
    },
  },
)
</script>

<template>
  <FormPage
    :title="id ? t('volume.editTitle', { name: volume?.name ?? '' }) : t('volume.create')"
    :back
    :back-label="t('nav.volumes')"
    :action="id ? t('common.save') : t('volume.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <FormSection :title="t('form.basics')">
        <Field :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="64" autocomplete="off" />
        </Field>
      </FormSection>
      <FormSection :title="t('volume.capacity')" :hint="t('volume.growOnly')">
        <ResourceFields
          v-model="draft"
          :keys="['storage_mb']"
          :max="max || undefined"
          :min="{ storage_mb: id ? current : 128 }"
          :labels="{ storage_mb: t('volume.size') }"
        />
        <Field v-if="!id && meta?.storage_classes.length" :label="t('volume.storageClass')">
          <Select
            v-model="draft.storage_class"
            :options="[
              { value: '', label: t('volume.defaultClass') },
              ...meta.storage_classes.map((value) => ({ value, label: value })),
            ]"
          />
        </Field>
      </FormSection>
    </template>

    <template #aside>
      <div v-if="projected">
        <h3 class="text-muted mb-3 text-xs">
          {{ t(id ? 'usage.afterSave' : 'usage.afterCreate') }}
        </h3>
        <UsageMeters :usage="projected" :only="['storage_mb']" />
      </div>
    </template>
  </FormPage>
</template>
