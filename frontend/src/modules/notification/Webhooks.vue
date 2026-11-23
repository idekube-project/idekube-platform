<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Send, Settings } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { kindKey } from './text'

// The platform's webhooks as the settings hold them, to try each.
interface Webhook {
  name: string
  format: string
  kinds: string[]
}

const { t, te } = useI18n()
const { data: hooks } = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) =>
    ((all.find(({ name }) => name === 'notification')?.value as { webhooks?: Webhook[] })
      ?.webhooks ?? []) as Webhook[],
})
const label = (kind: string) => (te(`${kindKey(kind)}.label`) ? t(`${kindKey(kind)}.label`) : kind)
const heard = (w: Webhook) =>
  w.kinds.length
    ? t('modules.notification.webhookKinds', { kinds: w.kinds.map(label).join(', ') })
    : t('modules.notification.everyKind')
const trial = useAction(
  (name: string) =>
    unwrap(api.POST('/v1/notifications/webhooks/{name}/test', { params: { path: { name } } })),
  { invalidate: [], success: (name) => t('modules.notification.webhookTested', { name }) },
)
const none = computed(() => hooks.value?.length === 0)
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex items-start gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('modules.notification.webhooksTitle') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.notification.webhooksHint') }}</p>
      </div>
      <Button variant="ghost" size="sm" as-child>
        <RouterLink to="/settings?section=notification">
          <Settings />{{ t('modules.notification.toSettings') }}
        </RouterLink>
      </Button>
    </header>
    <p v-if="none" class="text-muted-foreground">{{ t('modules.notification.noWebhooks') }}</p>
    <ul v-else class="divide-border divide-y">
      <li v-for="hook in hooks" :key="hook.name" class="flex items-center gap-3 py-2.5">
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{ hook.name }}
            <span class="text-muted-foreground text-xs font-normal">
              · {{ t(`modules.notification.formats.${hook.format}`) }}
            </span>
          </p>
          <p class="text-muted-foreground truncate text-xs">{{ heard(hook) }}</p>
        </div>
        <Button
          variant="outline"
          size="sm"
          :loading="trial.isPending.value && trial.variables.value === hook.name"
          @click="trial.mutate(hook.name)"
        >
          <Send />{{ t('modules.notification.testWebhook') }}
        </Button>
      </li>
    </ul>
  </section>
</template>
