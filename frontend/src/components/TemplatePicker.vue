<script setup lang="ts">
import { CircleAlert, LoaderCircle, Plus } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import RadioCards from '@/components/common/RadioCards.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import TemplateSummary from '@/components/TemplateSummary.vue'
import { Button } from '@/components/ui/button'
import { useMe } from '@/composables/me'
import type { UsableTemplatesHandle } from '@/composables/templates'
import { errorText } from '@/i18n/errors'

const model = defineModel<string>({ required: true })
const props = defineProps<{
  picker: UsableTemplatesHandle
}>()

const { t } = useI18n()
const { can } = useMe()
const search = computed({
  get: () => props.picker.search.value,
  set: (value: string) => {
    props.picker.setSearch(value)
  },
})
const showSearch = computed(
  () =>
    !props.picker.error.value &&
    (!!search.value || props.picker.total.value > 8 || props.picker.hasMore.value),
)
</script>

<template>
  <div class="space-y-3">
    <div
      v-if="picker.error.value"
      role="alert"
      class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div class="space-y-2">
        <p class="font-medium">{{ t('table.loadFailed') }}</p>
        <p class="text-xs opacity-90">{{ errorText(picker.error.value) }}</p>
        <Button type="button" variant="outline" size="sm" @click="picker.refetch()">
          {{ t('common.retry') }}
        </Button>
      </div>
    </div>
    <template v-else>
      <div
        v-if="picker.requestedUnavailable.value"
        role="status"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-3 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <p>
          {{
            t(
              picker.options.value.length
                ? 'workspace.requestedTemplateUnavailableFallback'
                : 'workspace.requestedTemplateUnavailable',
            )
          }}
        </p>
      </div>
      <SearchInput v-if="showSearch" v-model="search" :placeholder="t('template.search')" />
      <div
        v-if="picker.ready.value && !picker.options.value.length && !picker.loading.value"
        class="space-y-2"
      >
        <div v-if="search" class="flex flex-wrap items-center justify-between gap-2 text-sm">
          <p class="text-muted-foreground">{{ t('table.noMatches') }}</p>
          <Button type="button" variant="outline" size="sm" @click="search = ''">
            {{ t('table.clearFilters') }}
          </Button>
        </div>
        <div
          v-else
          role="alert"
          class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
        >
          <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <div class="space-y-2">
            <p class="font-medium">{{ t('workspace.noTemplates') }}</p>
            <p class="text-xs opacity-90">{{ t('workspace.noTemplatesHint') }}</p>
            <div class="flex flex-wrap gap-2">
              <Button
                v-if="can('template:author')"
                variant="outline"
                size="sm"
                :as="RouterLink"
                :to="{ name: 'template-new' }"
              >
                <Plus />{{ t('template.create') }}
              </Button>
              <Button
                variant="outline"
                size="sm"
                :as="RouterLink"
                :to="
                  can('template:review')
                    ? { name: 'templates', query: { view: 'review' } }
                    : { name: 'templates' }
                "
              >
                {{
                  t(
                    can('template:review')
                      ? 'workspace.reviewTemplates'
                      : 'workspace.viewTemplates',
                  )
                }}
              </Button>
            </div>
          </div>
        </div>
      </div>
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
        type="button"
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
    </template>
  </div>
</template>
