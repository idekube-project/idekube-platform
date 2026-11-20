<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { locationsQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'

// The worker something new goes to: chosen, or decided by what it mounts.
const model = defineModel<string>({ required: true })
const props = defineProps<{ fixed?: string }>()
const { t } = useI18n()
const { data: locations } = useQuery(locationsQuery)

const options = computed(() => [
  { value: '', label: t('worker.automatic') },
  ...(locations.value ?? [])
    .filter(({ id, accepting }) => accepting || id === props.fixed)
    .map(({ id, title, online }) => ({
      value: id,
      label: online ? title : `${title} · ${t('worker.offline')}`,
    })),
])
const shown = computed({
  get: () => props.fixed ?? model.value,
  set: (value) => (model.value = value),
})
</script>

<template>
  <FormField
    v-if="(locations?.length ?? 0) > 1"
    :label="t('workspace.worker')"
    :hint="t(fixed ? 'worker.fixedByVolumes' : 'worker.placeHint')"
  >
    <OptionSelect v-model="shown" :options :disabled="!!fixed" />
  </FormField>
</template>
