<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import Switch from '@/components/ui/Switch.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'

const { t, te } = useI18n()
const { me } = useMe()

const queryClient = useQueryClient()
const key = ['notifications', 'preferences']
const { data: preferences } = useQuery({
  queryKey: key,
  queryFn: () => unwrap(api.GET('/v1/notifications/preferences')),
})
const choose = useAction(
  (choice: { kind: string; email: boolean }) =>
    unwrap(api.PUT('/v1/notifications/preferences', { body: [choice] })),
  { invalidate: ['notifications'], success: () => t('plugins.notification.saved') },
)
// The switch shows the choice at once; a refused one is undone when the
// preferences are read again.
function set(kind: string, email: boolean) {
  queryClient.setQueryData(key, (list: typeof preferences.value) =>
    list?.map((p) => (p.kind === kind ? { ...p, email } : p)),
  )
  choose.mutate({ kind, email })
}
const label = (kind: string) =>
  te(`plugins.notification.kinds.${kind}.label`)
    ? t(`plugins.notification.kinds.${kind}.label`)
    : kind
</script>

<template>
  <section class="border-line bg-surface max-w-2xl space-y-4 rounded-xl border p-5">
    <header>
      <h2 class="text-base font-semibold">{{ t('plugins.notification.byEmailTitle') }}</h2>
      <p class="text-muted mt-1">
        {{
          me?.email
            ? t('plugins.notification.byEmailHint', { email: me.email })
            : t('plugins.notification.noEmail')
        }}
      </p>
    </header>
    <ul class="divide-line divide-y">
      <li
        v-for="preference in preferences"
        :key="preference.kind"
        class="flex items-center justify-between gap-4 py-2.5"
      >
        <span>{{ label(preference.kind) }}</span>
        <Switch
          :model-value="preference.email"
          :disabled="!me?.email"
          :aria-label="label(preference.kind)"
          @update:model-value="set(preference.kind, $event)"
        />
      </li>
    </ul>
  </section>
</template>
