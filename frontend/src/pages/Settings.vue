<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import { CircleAlert, Puzzle, TriangleAlert } from 'lucide-vue-next'
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, queriesOf } from '@/api/query'
import Segmented from '@/components/common/Segmented.vue'
import SideNav from '@/components/common/SideNav.vue'
import State from '@/components/common/State.vue'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { placeOf, settingsGroups } from '@/components/settings/sections'
import { ownerOf, useSettingsText } from '@/components/settings/text'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { toast } from '@/composables/toast'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { changes, clone, type JsonSchema } from '@/lib/schemaForm'

const YamlEditor = defineAsyncComponent(() => import('@/components/common/YamlEditor.vue'))

const { t } = useI18n()
const { can } = useMe()
const queryClient = useQueryClient()
const active = useQueryParam('section')

// Which plugins are on is changed on the plugins page; a module's own page
// edits the sections it says.
const {
  data: sections,
  error,
  isPending,
  refetch,
} = useQuery({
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
// A section of a distribution's own plugin may name no icon.
const groups = computed(() =>
  settingsGroups
    .map((group) => ({
      label: t(`settings.groups.${group}`),
      items: (sections.value ?? [])
        .filter(({ name }) => placeOf(name).group === group)
        .map((item) => ({
          value: item.name,
          label: sectionTitle(item),
          icon: placeOf(item.name).icon ?? Puzzle,
        })),
    }))
    .filter(({ items }) => items.length),
)

const draft = ref<Record<string, unknown>>({})
const mode = ref<'form' | 'yaml'>('form')
const reset = () => (draft.value = clone(section.value?.value ?? {}))
watch(
  section,
  (next, prev) => {
    if (!next) return
    if (!prev || prev.name !== next.name) {
      draft.value = clone(next.value)
      mode.value = 'form'
      return
    }
    // Preserve unsaved edits across background /v1/settings refetches.
    if (Object.keys(changes(prev.value, draft.value)).length === 0) {
      draft.value = clone(next.value)
    }
  },
  { immediate: true },
)
const pending = computed(() => changes(section.value?.value ?? {}, draft.value))
const dirty = computed(() => Object.keys(pending.value).length > 0)
const writable = computed(() => can('settings:write'))

const confirmDiscard = () =>
  confirm({
    title: t('form.discardTitle'),
    body: t('form.discardBody'),
    action: t('form.discard'),
  })

let pendingSection: string | null = null
async function selectSection(name: string) {
  if (name === section.value?.name) return
  if (dirty.value && !(await confirmDiscard())) return
  pendingSection = name
  active.value = name
}

onBeforeRouteUpdate((to, from) => {
  const next = typeof to.query.section === 'string' ? to.query.section : ''
  if (pendingSection !== null && next === pendingSection) {
    pendingSection = null
    return true
  }
  pendingSection = null
  if (to.query.section === from.query.section || !dirty.value) return true
  return confirmDiscard()
})
onBeforeRouteLeave(() => !dirty.value || confirmDiscard())
useEventListener(window, 'beforeunload', (event) => dirty.value && event.preventDefault())

const save = useAction(
  async () => {
    const name = section.value!.name
    await unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name } },
        body: pending.value as never,
      }),
    )
    return name
  },
  {
    invalidate: ['settings', 'meta', 'users', 'workers', 'template-language'],
    success: () => t('settings.saved'),
    done: () => {
      if (section.value) reset()
    },
  },
)

// Sections whose saved settings can be tested against what they configure.
interface SectionCheck {
  allowed: () => boolean
  label: () => string
  run: () => Promise<void>
}
const checks: Record<string, SectionCheck> = {
  object_storage: {
    allowed: () => can('settings:read'),
    label: () => t('settings.check'),
    run: async () => {
      await unwrap(api.POST('/v1/object-storage/check'))
      toast.success(t('settings.checked'))
    },
  },
  notification: {
    allowed: () => can('notification:send'),
    label: () => t('modules.notification.test'),
    run: async () => {
      const { queued } = await unwrap(api.POST('/v1/notifications/test'))
      await queryClient.invalidateQueries(queriesOf('notifications'))
      if (queued) toast.success(t('modules.notification.testQueued'))
      else toast.error(t('modules.notification.testNotQueued'))
    },
  },
}
const activeCheck = computed(() => {
  const entry = section.value ? checks[section.value.name] : undefined
  return entry?.allowed() ? entry : undefined
})
const check = useAction((name: string) => checks[name]!.run(), {
  invalidate: [],
})

const resetField = useAction(
  async ({ name, key }: { name: string; key: string }) => {
    const updated = await unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name } },
        body: { [key]: null } as never,
      }),
    )
    if (section.value?.name === name) {
      const next = { ...draft.value }
      if (key in updated.value) next[key] = clone(updated.value[key])
      else delete next[key]
      draft.value = next
    }
    return updated
  },
  {
    invalidate: ['settings', 'meta', 'users', 'workers', 'template-language'],
    success: () => t('settings.resetDone'),
  },
)
async function confirmResetField(key: string) {
  const current = section.value
  if (!current) return
  const confirmed = await confirm({
    title: t('settings.resetFieldTitle', { field: text(key).label }),
    body: t('settings.resetFieldBody'),
    action: t('settings.reset'),
  })
  if (confirmed) resetField.mutate({ name: current.name, key })
}
</script>

<template>
  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  >
    <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
  </State>
  <div
    v-else-if="isPending && !section"
    class="grid items-start gap-6 md:grid-cols-[13rem_1fr]"
    aria-busy="true"
  >
    <Skeleton class="h-80 rounded-xl" />
    <Skeleton class="h-96 max-w-3xl rounded-xl" />
  </div>
  <div v-else-if="section && schema" class="grid items-start gap-6 md:grid-cols-[13rem_1fr]">
    <SideNav
      :model-value="section.name"
      :label="t('nav.settings')"
      :groups
      class="md:sticky md:top-20"
      @update:model-value="selectSection"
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
          @reset="confirmResetField"
        />
        <YamlEditor v-else v-model="draft" :label="sectionTitle(section)" :readonly="!writable" />
      </div>
      <footer
        v-if="(writable && dirty) || activeCheck"
        class="bg-card/95 sticky bottom-0 flex flex-wrap items-center gap-2 rounded-b-xl border-t px-6 py-3 backdrop-blur"
      >
        <Button
          v-if="activeCheck && !dirty"
          variant="outline"
          :title="t('settings.checkHint')"
          :loading="check.isPending.value"
          @click="check.mutate(section.name)"
        >
          {{ activeCheck.label() }}
        </Button>
        <template v-if="writable && dirty">
          <span class="text-muted-foreground mr-auto text-sm">{{ t('settings.unsaved') }}</span>
          <Button variant="outline" @click="reset">{{ t('settings.discard') }}</Button>
          <Button type="submit" :loading="save.isPending.value">{{ t('common.save') }}</Button>
        </template>
      </footer>
    </form>
  </div>
</template>
