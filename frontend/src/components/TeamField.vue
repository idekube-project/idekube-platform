<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Field from '@/components/ui/Field.vue'
import Select from '@/components/ui/Select.vue'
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
  <Field v-if="options.length > 1" :label="t('team.label')" :hint="t('team.ownsHint')">
    <Select v-model="model" :options />
  </Field>
</template>
