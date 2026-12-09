<script setup lang="ts">
import { apiQuery, metaQuery } from '@/api/query'
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { Trash2 } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'
import { kindKey } from './text'

type Format = Schemas['WebhookIn']['format']
const FORMATS: Format[] = ['json', 'slack', 'feishu', 'dingtalk']

const { t, te, locale } = useI18n()
const { me } = useMe()
const { data: meta } = useQuery(metaQuery)
const mailing = computed(() => !!meta.value?.notification.email && !!me.value?.email)
const hint = computed(() => {
  if (!meta.value?.notification.email) return t('modules.notification.noMailServer')
  return me.value?.email
    ? t('modules.notification.byEmailHint', { email: me.value.email })
    : t('modules.notification.noEmail')
})

// Someone's webhook: none until they set one, which the API answers 404 to.
const webhooksOn = computed(() => !!meta.value?.notification.webhooks)
const { data: webhook } = useQuery({
  ...apiQuery('/v1/notifications/webhook'),
  enabled: webhooksOn,
  retry: false,
})
const hooked = computed(() => webhooksOn.value && !!webhook.value)
const url = ref('')
const format = ref<Format>('json')
const saveHook = useAction(
  () =>
    unwrap(
      api.PUT('/v1/notifications/webhook', { body: { url: url.value, format: format.value } }),
    ),
  {
    invalidate: ['notifications'],
    success: () => t('modules.notification.webhookSaved'),
    done: () => (url.value = ''),
  },
)
const removeHook = useAction(() => unwrap(api.DELETE('/v1/notifications/webhook')), {
  invalidate: ['notifications'],
  success: () => t('modules.notification.webhookRemoved'),
})
async function confirmRemove() {
  if (
    await confirm({
      title: t('modules.notification.webhookRemove'),
      body: t('modules.notification.webhookRemoveBody'),
      action: t('common.delete'),
    })
  )
    removeHook.mutate()
}

const queryClient = useQueryClient()
const preferencesQuery = apiQuery('/v1/notifications/preferences')
const {
  data: preferences,
  isPending: preferencesPending,
  error: preferencesError,
  refetch: refetchPreferences,
} = useQuery(preferencesQuery)
const choose = useAction(
  ({ chosen }: { chosen: Schemas['Preference']; previous: Schemas['Preference'] }) =>
    unwrap(api.PUT('/v1/notifications/preferences', { body: [chosen] })),
  {
    invalidate: ['notifications'],
    invalidateOnError: true,
    success: () => t('modules.notification.saved'),
    onError: (_err, { previous }) => {
      queryClient.setQueryData(preferencesQuery.queryKey, (list) =>
        list?.map((p) => (p.kind === previous.kind ? previous : p)),
      )
    },
  },
)
// The switch shows the choice at once; a refused one restores that row
// immediately and refetches.
function set(preference: Schemas['Preference'], change: Partial<Schemas['Preference']>) {
  const chosen = { ...preference, ...change }
  queryClient.setQueryData(preferencesQuery.queryKey, (list) =>
    list?.map((p) => (p.kind === chosen.kind ? chosen : p)),
  )
  choose.mutate({ chosen, previous: preference })
}
const label = (kind: string) => (te(`${kindKey(kind)}.label`) ? t(`${kindKey(kind)}.label`) : kind)
</script>

<template>
  <div class="max-w-2xl space-y-4">
    <section v-if="webhooksOn" class="border-border bg-card space-y-3 rounded-xl border p-5">
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.notification.webhookTitle') }}</h2>
        <p class="text-muted-foreground mt-1">{{ t('modules.notification.webhookHint') }}</p>
      </header>
      <div v-if="webhook" class="bg-muted flex items-center gap-3 rounded-md px-3 py-2">
        <div class="min-w-0 flex-1">
          <p class="truncate font-medium">
            {{
              t('modules.notification.webhookTo', {
                host: webhook.host,
                format: t(`modules.notification.formats.${webhook.format}`),
              })
            }}
          </p>
          <p v-if="webhook.last_error" class="text-destructive text-xs">
            {{ t('modules.notification.webhookLastFailed', { error: webhook.last_error }) }}
          </p>
          <p v-else-if="webhook.last_at" class="text-muted-foreground text-xs">
            {{ t('modules.notification.webhookLast', { when: dateTime(webhook.last_at, locale) }) }}
          </p>
        </div>
        <IconButton :label="t('modules.notification.webhookRemove')" @click="confirmRemove">
          <Trash2 />
        </IconButton>
      </div>
      <form class="grid gap-3 sm:grid-cols-[1fr_12rem]" @submit.prevent="saveHook.mutate()">
        <FormField
          :label="t('modules.notification.webhookURL')"
          :hint="t('modules.notification.webhookURLHint')"
        >
          <Input v-model="url" type="url" required maxlength="2048" autocomplete="off" />
        </FormField>
        <FormField :label="t('modules.notification.webhookFormat')">
          <OptionSelect
            v-model="format"
            :options="
              FORMATS.map((f) => ({ value: f, label: t(`modules.notification.formats.${f}`) }))
            "
          />
        </FormField>
        <div>
          <Button type="submit" variant="outline" :loading="saveHook.isPending.value">
            {{ t('modules.notification.webhookSave') }}
          </Button>
        </div>
      </form>
    </section>
    <section v-else-if="meta" class="border-border bg-card rounded-xl border p-5">
      <h2 class="text-base font-semibold">{{ t('modules.notification.webhookTitle') }}</h2>
      <p class="text-muted-foreground mt-1">{{ t('modules.notification.webhooksOff') }}</p>
    </section>

    <section class="border-border bg-card space-y-4 rounded-xl border p-5">
      <header>
        <h2 class="text-base font-semibold">
          {{ hooked ? t('modules.notification.channels') : t('modules.notification.byEmailTitle') }}
        </h2>
        <p class="text-muted-foreground mt-1">{{ hint }}</p>
      </header>
      <div v-if="preferencesError" class="flex flex-wrap items-center gap-3 text-sm">
        <p class="text-destructive flex-1">{{ errorText(preferencesError) }}</p>
        <Button variant="outline" size="sm" @click="refetchPreferences()">
          {{ t('common.retry') }}
        </Button>
      </div>
      <div v-else-if="preferencesPending && !preferences" class="space-y-3" aria-busy="true">
        <div v-for="n in 4" :key="n" class="flex items-center justify-between gap-4 py-1">
          <Skeleton class="h-4 w-48" />
          <Skeleton class="h-5 w-9 rounded-full" />
        </div>
      </div>
      <table v-else class="w-full">
        <thead v-if="hooked" class="text-muted-foreground text-xs">
          <tr>
            <th></th>
            <th class="w-24 pb-1 text-center font-normal">
              {{ t('modules.notification.byEmail') }}
            </th>
            <th class="w-24 pb-1 text-center font-normal">
              {{ t('modules.notification.byWebhook') }}
            </th>
          </tr>
        </thead>
        <tbody class="divide-border divide-y">
          <tr v-for="preference in preferences" :key="preference.kind">
            <td class="py-2.5">
              {{ label(preference.kind) }}
              <span v-if="preference.email_off" class="text-muted-foreground block text-xs">
                {{ t('modules.notification.emailOff') }}
              </span>
            </td>
            <td class="w-24 text-center">
              <Switch
                :model-value="preference.email && !preference.email_off"
                :disabled="!mailing || preference.email_off"
                :aria-label="label(preference.kind)"
                @update:model-value="set(preference, { email: $event })"
              />
            </td>
            <td v-if="hooked" class="w-24 text-center">
              <Switch
                :model-value="preference.webhook ?? true"
                :aria-label="`${label(preference.kind)} · ${t('modules.notification.byWebhook')}`"
                @update:model-value="set(preference, { webhook: $event })"
              />
            </td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>
