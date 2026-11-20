<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { useTeam } from '@/composables/team'

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const { creatable } = useTeam()
const options = computed(() =>
  creatable.value.map((team) => ({
    value: team.id,
    label: team.personal ? t('team.personal') : team.name,
  })),
)
</script>

<template>
  <FormField v-if="options.length > 1" :label="t('team.label')" :hint="t('team.ownsHint')">
    <OptionSelect v-model="model" :options />
  </FormField>
</template>
