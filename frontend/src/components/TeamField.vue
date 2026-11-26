<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import FormField from '@/components/common/FormField.vue'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import { useTeam } from '@/composables/team'

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const { creatable } = useTeam()
const options = computed<TeamPickerItem[]>(() =>
  creatable.value.map((team) => ({
    id: team.id,
    name: team.name,
    personal: team.personal,
    label: team.personal ? t('team.personal') : team.name,
  })),
)
</script>

<template>
  <FormField v-if="options.length > 1" :label="t('team.label')" :hint="t('team.ownsHint')">
    <TeamPicker
      :teams="options"
      :selected-id="model"
      :aria-label="t('team.label')"
      @select="(id) => (model = id)"
    />
  </FormField>
</template>
