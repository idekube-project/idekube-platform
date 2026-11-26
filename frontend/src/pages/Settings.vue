<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, TriangleAlert } from 'lucide-vue-next'
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import Segmented from '@/components/common/Segmented.vue'
import SideNav from '@/components/common/SideNav.vue'
import State from '@/components/common/State.vue'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { ownerOf, useSettingsText } from '@/components/settings/text'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { changes, clone, type JsonSchema } from '@/lib/schemaForm'
import type { SettingsGroup } from '@/modules/types'

const YamlEditor = defineAsyncComponent(() => import('@/components/common/YamlEditor.vue'))

const { t } = useI18n()
const { can } = useMe()
const active = useQueryParam('section')

// Where the platform's sections are listed; a module's say where theirs go.
const GROUPS: Record<Exclude<SettingsGroup, 'integrations'>, string[]> = {
  general: ['platform', 'logging', 'audit', 'jobs'],
  access: ['auth', 'security', 'access', 'mcp'],
  resources: ['teams', 'billing', 'workspaces', 'archive'],
  infrastructure: ['worker', 'object_storage'],
}
const ORDER: SettingsGroup[] = ['general', 'access', 'resources', 'infrastructure', 'integrations']

const groupOf = (name: string): SettingsGroup =>
  (Object.entries(GROUPS).find(([, names]) => names.includes(name))?.[0] as SettingsGroup) ??
  ownerOf(name)?.settings?.group ??
  'integrations'

// Which plugins are on is changed on the plugins page; a module's own page
// edits the sections it says.
const { data: sections, error } = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) => all.filter(({ name }) => name !== 'plugins' && !ownerOf(name)?.settings?.page),
})
const section = computed(
  () => sections.value?.find(({ name }) => name === active.value) ?? sections.value?.[0],
)
const schema = computed(() => section.value?.json_schema as JsonSchema | undefined)

const { sectionTitle, fieldText } = useSettingsText(
  () =>
    sections.value?.find(({ name }) => name === 'platform')?.value?.external_url as
      string | undefined,
)
const text = fieldText(() => section.value!.name)
const groups = computed(() =>
  ORDER.map((group) => ({
    label: t(`settings.groups.${group}`),
    items: (sections.value ?? [])
      .filter(({ name }) => groupOf(name) === group)
      .map((item) => ({ value: item.name, label: sectionTitle(item) })),
  })).filter(({ items }) => items.length),
)

const draft = ref<Record<string, unknown>>({})
const mode = ref<'form' | 'yaml'>('form')
const reset = () => (draft.value = clone(section.value?.value ?? {}))
watch(section, reset, { immediate: true })
watch(
  () => section.value?.name,
  () => (mode.value = 'form'),
)
const pending = computed(() => changes(section.value?.value ?? {}, draft.value))
const dirty = computed(() => Object.keys(pending.value).length > 0)
const writable = computed(() => can('settings:write'))

const save = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: section.value!.name } },
        body: pending.value as never,
      }),
    ),
  { invalidate: ['settings', 'meta', 'users'], success: () => t('settings.saved') },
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
  { invalidate: ['settings', 'meta', 'users'], success: () => t('settings.resetDone') },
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
  <div v-else-if="section && schema" class="grid items-start gap-6 md:grid-cols-[13rem_1fr]">
    <SideNav
      :model-value="section.name"
      :label="t('nav.settings')"
      :groups
      class="md:sticky md:top-20"
      @update:model-value="active = $event"
    />
    <form
      class="bg-card max-w-3xl min-w-0 rounded-xl border"
      :aria-label="sectionTitle(section)"
      @submit.prevent="save.mutate()"
    >
      <header class="flex items-center gap-4 px-6 pt-5 pb-4">
        <h2 class="flex-1 text-base font-semibold">{{ sectionTitle(section) }}</h2>
        <Segmented
          v-model="mode"
          :label="t('settings.mode')"
          :options="[
            { value: 'form', label: t('settings.form') },
            { value: 'yaml', label: t('settings.yaml') },
          ]"
        />
      </header>
      <div class="px-6 pb-6">
        <p
          v-if="section.problem"
          class="bg-warning/10 text-warning mb-5 flex items-start gap-2 rounded-lg p-3 text-sm"
          role="note"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          {{ t('settings.problem', { problem: section.problem }) }}
        </p>
        <SchemaForm
          v-if="mode === 'form'"
          :key="section.name"
          v-model="draft"
          :schema
          :text
          :overridden="section.overridden"
          :disabled="!writable"
          @reset="(key) => resetField.mutate(key)"
        />
        <YamlEditor v-else v-model="draft" :label="sectionTitle(section)" :readonly="!writable" />
      </div>
      <footer
        v-if="writable && (dirty || checks[section.name])"
        class="bg-card/95 sticky bottom-0 flex flex-wrap items-center gap-2 rounded-b-xl border-t px-6 py-3 backdrop-blur"
      >
        <Button
          v-if="checks[section.name] && !dirty"
          variant="outline"
          :title="t('settings.checkHint')"
          :loading="check.isPending.value"
          @click="check.mutate()"
        >
          {{ t('settings.check') }}
        </Button>
        <template v-if="dirty">
          <span class="text-muted-foreground mr-auto text-sm">{{ t('settings.unsaved') }}</span>
          <Button variant="outline" @click="reset">{{ t('settings.discard') }}</Button>
          <Button type="submit" :loading="save.isPending.value">{{ t('common.save') }}</Button>
        </template>
      </footer>
    </form>
  </div>
</template>
