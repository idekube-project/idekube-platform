<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { locationsQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'

// The worker something new goes to: chosen, or decided by what it mounts,
// or, deferred, by the first workspace that mounts it.
const model = defineModel<string>({ required: true })
const props = defineProps<{ fixed?: string; deferred?: boolean; required?: boolean }>()
const { t } = useI18n()
const { data: locations } = useQuery(locationsQuery)

const options = computed(() => [
  ...(props.required
    ? []
    : [{ value: '', label: t(props.deferred ? 'worker.firstUse' : 'worker.automatic') }]),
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
const visible = computed(() =>
  props.required
    ? options.value.length > 0
    : (locations.value?.length ?? 0) > 1 && (!!props.fixed || options.value.length > 1),
)
</script>

<template>
  <FormField
    v-if="visible"
    :label="t('workspace.worker')"
    :hint="
      t(
        fixed
          ? 'worker.fixedByVolumes'
          : required
            ? 'worker.requiredHint'
            : deferred
              ? 'worker.deferHint'
              : 'worker.placeHint',
      )
    "
  >
    <OptionSelect
      v-model="shown"
      :options
      :placeholder="required ? t('worker.pick') : undefined"
      :disabled="!!fixed"
    />
  </FormField>
</template>
