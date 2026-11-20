<script setup lang="ts">
import { plugins } from '@/plugins'
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, TriangleAlert } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import SchemaForm from '@/components/SchemaForm.vue'
import { Button } from '@/components/ui/button'
import SideNav from '@/components/common/SideNav.vue'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { changes, clone, type Field, type JsonSchema } from '@/lib/schemaForm'

const { t, te } = useI18n()
const { can } = useMe()
const active = useQueryParam('section')

// Which plugins are on is changed on the plugins page.
const { data: sections, error } = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) => all.filter(({ name }) => name !== 'plugins'),
})
const section = computed(
  () => sections.value?.find(({ name }) => name === active.value) ?? sections.value?.[0],
)

const draft = ref<Record<string, unknown>>({})
const reset = () => (draft.value = clone(section.value?.value ?? {}))
watch(section, reset, { immediate: true })
const pending = computed(() => changes(section.value?.value ?? {}, draft.value))
const dirty = computed(() => Object.keys(pending.value).length > 0)

// A plugin's sections, named <plugin> or <plugin>_*, are labelled among its
// own messages, under settings.
const ownerOf = (name: string) =>
  plugins.find((p) => name === p.name || name.startsWith(`${p.name}_`))?.name
const labelled = (name: string, key: string, fallback: string) => {
  const plugin = ownerOf(name)
  const found = [`settings.${key}`, plugin && `plugins.${plugin}.settings.${key}`].find(
    (k) => k && te(k),
  )
  return found ? t(found) : fallback
}
const sectionTitle = ({ name, title }: { name: string; title: string }) =>
  labelled(name, `sections.${name}`, title)
const fieldLabel = (field: Field) =>
  labelled(section.value?.name ?? '', `fields.${section.value?.name}.${field.key}`, field.title)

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
// Sections whose settings can be tried against what they configure.
const checks: Record<string, { run: () => Promise<unknown>; done: string }> = {
  object_storage: {
    run: () => unwrap(api.POST('/v1/object-storage/check')),
    done: 'settings.checked',
  },
}
const check = useAction(() => checks[section.value!.name]!.run(), {
  invalidate: [],
  success: () => t(checks[section.value!.name]!.done),
})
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
    <SideNav
      :model-value="section.name"
      :label="t('nav.settings')"
      :items="sections!.map((item) => ({ value: item.name, label: sectionTitle(item) }))"
      @update:model-value="active = $event"
    />
    <form
      class="border-border bg-card max-w-2xl rounded-xl border p-5"
      @submit.prevent="save.mutate()"
    >
      <h2 class="mb-1 text-base font-semibold">{{ sectionTitle(section) }}</h2>
      <p class="text-muted-foreground mb-5">{{ t('settings.live') }}</p>
      <p
        v-if="section.problem"
        class="bg-warning/10 text-warning mb-5 flex items-start gap-2 rounded-lg p-3 text-xs"
        role="note"
      >
        <TriangleAlert class="mt-px size-3.5 shrink-0" aria-hidden="true" />
        {{ t('settings.problem', { problem: section.problem }) }}
      </p>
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
        <Button
          v-if="checks[section.name]"
          variant="outline"
          class="mr-auto"
          :disabled="dirty"
          :title="t('settings.checkHint')"
          :loading="check.isPending.value"
          @click="check.mutate()"
        >
          {{ t('settings.check') }}
        </Button>
        <Button variant="outline" :disabled="!dirty" @click="reset">
          {{ t('settings.discard') }}
        </Button>
        <Button type="submit" :disabled="!dirty" :loading="save.isPending.value">
          {{ t('common.save') }}
        </Button>
      </footer>
    </form>
  </div>
</template>
