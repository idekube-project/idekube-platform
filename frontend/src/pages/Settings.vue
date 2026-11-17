<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import SchemaForm from '@/components/SchemaForm.vue'
import Button from '@/components/ui/Button.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { changes, clone, type Field, type JsonSchema } from '@/lib/schemaForm'

const { t, te } = useI18n()
const { can } = useMe()
const active = useQueryParam('section')

const { data: sections, error } = useQuery({
  queryKey: ['settings'],
  queryFn: () => unwrap(api.GET('/v1/settings')),
})
const section = computed(
  () => sections.value?.find(({ name }) => name === active.value) ?? sections.value?.[0],
)

const draft = ref<Record<string, unknown>>({})
const reset = () => (draft.value = clone(section.value?.value ?? {}))
watch(section, reset, { immediate: true })
const pending = computed(() => changes(section.value?.value ?? {}, draft.value))
const dirty = computed(() => Object.keys(pending.value).length > 0)

const sectionTitle = ({ name, title }: { name: string; title: string }) =>
  te(`settings.sections.${name}`) ? t(`settings.sections.${name}`) : title
const fieldLabel = (field: Field) => {
  const key = `settings.fields.${section.value?.name}.${field.key}`
  return te(key) ? t(key) : field.title
}

const save = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: section.value!.name } },
        body: pending.value as never,
      }),
    ),
  { invalidate: ['settings', 'meta'], success: () => t('settings.saved') },
)
const resetField = useAction(
  (key: string) =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: section.value!.name } },
        body: { [key]: null } as never,
      }),
    ),
  { invalidate: ['settings', 'meta'], success: () => t('settings.resetDone') },
)
</script>

<template>
  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  />
  <div v-else-if="section" class="grid items-start gap-5 md:grid-cols-[13rem_1fr]">
    <nav class="flex gap-1 overflow-x-auto md:flex-col" :aria-label="t('nav.settings')">
      <button
        v-for="item in sections"
        :key="item.name"
        class="h-9 shrink-0 rounded-md px-3 text-left whitespace-nowrap"
        :class="
          item.name === section.name
            ? 'bg-brand-soft text-brand-text font-medium'
            : 'text-muted hover:bg-raised hover:text-fg'
        "
        :aria-current="item.name === section.name ? 'page' : undefined"
        @click="active = item.name"
      >
        {{ sectionTitle(item) }}
      </button>
    </nav>
    <form
      class="border-line bg-surface max-w-2xl rounded-xl border p-5"
      @submit.prevent="save.mutate()"
    >
      <h2 class="mb-1 text-base font-semibold">{{ sectionTitle(section) }}</h2>
      <p class="text-muted mb-5">{{ t('settings.live') }}</p>
      <SchemaForm
        :key="section.name"
        v-model="draft"
        :schema="section.json_schema as JsonSchema"
        :label="fieldLabel"
        :disabled="!can('settings:write')"
        :reset-label="t('settings.reset')"
        @reset="(key) => resetField.mutate(key)"
      />
      <footer v-if="can('settings:write')" class="mt-6 flex justify-end gap-2">
        <Button :disabled="!dirty" @click="reset">
          {{ t('settings.discard') }}
        </Button>
        <Button type="submit" variant="primary" :disabled="!dirty" :loading="save.isPending.value">
          {{ t('common.save') }}
        </Button>
      </footer>
    </form>
  </div>
</template>
