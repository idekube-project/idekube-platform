<script setup lang="ts">
import { apiQuery, metaQuery } from '@/api/query'
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { kindKey } from './text'

const { t, te } = useI18n()
const { me } = useMe()
const { data: meta } = useQuery(metaQuery)
const hint = computed(() => {
  if (!meta.value?.notification.email) return t('modules.notification.noMailServer')
  return me.value?.email
    ? t('modules.notification.byEmailHint', { email: me.value.email })
    : t('modules.notification.noEmail')
})

const queryClient = useQueryClient()
const preferencesQuery = apiQuery('/v1/notifications/preferences')
const { data: preferences } = useQuery(preferencesQuery)
const choose = useAction(
  (choice: Schemas['Preference']) =>
    unwrap(api.PUT('/v1/notifications/preferences', { body: [choice] })),
  { invalidate: ['notifications'], success: () => t('modules.notification.saved') },
)
// The switch shows the choice at once; a refused one is undone when the
// preferences are read again.
function set(kind: Schemas['Preference']['kind'], email: boolean) {
  queryClient.setQueryData(preferencesQuery.queryKey, (list) =>
    list?.map((p) => (p.kind === kind ? { ...p, email } : p)),
  )
  choose.mutate({ kind, email })
}
const label = (kind: string) => (te(`${kindKey(kind)}.label`) ? t(`${kindKey(kind)}.label`) : kind)
</script>

<template>
  <section class="border-border bg-card max-w-2xl space-y-4 rounded-xl border p-5">
    <header>
      <h2 class="text-base font-semibold">{{ t('modules.notification.byEmailTitle') }}</h2>
      <p class="text-muted-foreground mt-1">{{ hint }}</p>
    </header>
    <ul class="divide-border divide-y">
      <li
        v-for="preference in preferences"
        :key="preference.kind"
        class="flex items-center justify-between gap-4 py-2.5"
      >
        <span>{{ label(preference.kind) }}</span>
        <Switch
          :model-value="preference.email"
          :disabled="!me?.email || !meta?.notification.email"
          :aria-label="label(preference.kind)"
          @update:model-value="set(preference.kind, $event)"
        />
      </li>
    </ul>
  </section>
</template>
