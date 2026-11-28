<script setup lang="ts">
import { LoaderCircle } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import RadioCards from '@/components/common/RadioCards.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import TemplateSummary from '@/components/TemplateSummary.vue'
import { Button } from '@/components/ui/button'
import type { UsableTemplatesHandle } from '@/composables/templates'

const model = defineModel<string>({ required: true })
const props = defineProps<{
  picker: UsableTemplatesHandle
}>()

const { t } = useI18n()
const search = computed({
  get: () => props.picker.search.value,
  set: (value: string) => {
    props.picker.setSearch(value)
  },
})
const showSearch = computed(
  () => !!search.value || props.picker.total.value > 8 || props.picker.hasMore.value,
)
</script>

<template>
  <div class="space-y-3">
    <SearchInput v-if="showSearch" v-model="search" :placeholder="t('template.search')" />
    <p
      v-if="picker.ready.value && !picker.options.value.length && !picker.loading.value"
      class="text-muted-foreground"
    >
      {{ search ? t('table.noMatches') : t('workspace.noTemplates') }}
    </p>
    <RadioCards
      v-if="picker.options.value.length"
      v-slot="{ option: item }"
      v-model="model"
      :options="picker.options.value"
      :label="t('workspace.template')"
    >
      <span class="block font-medium">{{ item.name }}</span>
      <span
        v-if="item.published?.spec.description"
        class="text-muted-foreground mt-0.5 mb-2 block"
        >{{ item.published.spec.description }}</span
      >
      <TemplateSummary v-if="item.published" :spec="item.published.spec" />
    </RadioCards>
    <Button
      v-if="picker.hasMore.value"
      variant="outline"
      size="sm"
      :disabled="picker.loadingMore.value"
      @click="picker.loadMore()"
    >
      <LoaderCircle
        v-if="picker.loadingMore.value"
        class="size-4 animate-spin"
        aria-hidden="true"
      />
      {{ t('common.loadMore') }}
    </Button>
  </div>
</template>
