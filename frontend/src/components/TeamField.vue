<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import FormField from '@/components/common/FormField.vue'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import { atLeast, useTeamDetail, useTeamSearch } from '@/composables/team'

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const { search, items, hasMore, loading, error, loadMore, refetch } = useTeamSearch({
  creatableOnly: true,
})

const toItem = (team: { id: string; name: string; personal: boolean }): TeamPickerItem => ({
  id: team.id,
  name: team.name,
  personal: team.personal,
  label: team.personal ? t('team.personal') : team.name,
})

const options = computed<TeamPickerItem[]>(() => items.value.map(toItem))
const missingId = computed(() =>
  model.value && !options.value.some((opt) => opt.id === model.value) ? model.value : undefined,
)
const { data: selectedDetail } = useTeamDetail(() => missingId.value)
const selectedItem = computed(() =>
  selectedDetail.value && atLeast(selectedDetail.value.my_role, 'member')
    ? toItem(selectedDetail.value)
    : undefined,
)
watch(
  [selectedDetail, items],
  ([detail, list]) => {
    if (!detail || atLeast(detail.my_role, 'member') || !list.length) return
    const fallback = list.find((team) => team.personal) ?? list[0]
    if (fallback && model.value === detail.id) model.value = fallback.id
  },
  { immediate: true },
)
const showField = computed(
  () => options.value.length > 1 || hasMore.value || !!search.value || !!error.value,
)
</script>

<template>
  <FormField v-if="showField" :label="t('team.label')" :hint="t('team.ownsHint')">
    <TeamPicker
      :teams="options"
      :selected-id="model"
      :selected-item
      :aria-label="t('team.label')"
      server-search
      :loading
      :has-more
      :error
      @select="(id) => (model = id)"
      @search="(q) => (search = q)"
      @load-more="loadMore"
      @retry="refetch()"
    />
  </FormField>
</template>
