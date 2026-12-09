<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, GraduationCap, Unlink } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'

type Connection = Schemas['ConnectionOut']

const { t, locale } = useI18n()
const {
  data: connections,
  error,
  isPending,
  refetch,
} = useQuery({ ...apiQuery('/v1/canvas/connections') })

const disconnect = useAction(
  (c: Connection) =>
    unwrap(
      api.DELETE('/v1/canvas/connections/{platform_id}/{subject}', {
        params: { path: { platform_id: c.platform_id, subject: c.subject } },
      }),
    ),
  { invalidate: ['canvas'], success: () => t('modules.canvas.disconnected') },
)
async function confirmDisconnect(c: Connection) {
  if (
    await confirm({
      title: t('modules.canvas.disconnectTitle', {
        person: c.name || c.email,
        platform: c.platform,
      }),
      body: t('modules.canvas.disconnectBody'),
      action: t('modules.canvas.disconnect'),
    })
  )
    disconnect.mutate(c)
}
</script>

<template>
  <div class="max-w-3xl space-y-4">
    <section class="border-border bg-card space-y-3 rounded-xl border p-5">
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.canvas.connections') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.canvas.connectionsHint') }}</p>
      </header>
      <State
        v-if="error && !connections"
        :icon="CircleAlert"
        tone="danger"
        :title="t('table.loadFailed')"
        :body="errorText(error)"
      >
        <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
      </State>
      <div v-else-if="isPending && !connections" class="space-y-2.5" aria-busy="true">
        <Skeleton v-for="n in 2" :key="n" class="h-12 rounded-lg" />
      </div>
      <p v-else-if="!connections?.length" class="text-muted-foreground">
        {{ t('modules.canvas.noConnections') }}
      </p>
      <ul v-else class="divide-border divide-y">
        <li
          v-for="c in connections"
          :key="`${c.platform_id}/${c.subject}`"
          class="flex items-center gap-3 py-2.5"
        >
          <GraduationCap class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <div class="min-w-0 flex-1">
            <p class="truncate font-medium">{{ c.name || c.email }} · {{ c.platform }}</p>
            <p class="text-muted-foreground truncate text-xs">
              {{ c.email }} ·
              {{ t('modules.canvas.connectedOn', { date: dateTime(c.connected_at, locale) }) }}
            </p>
          </div>
          <Button
            variant="ghost"
            size="sm"
            :loading="
              disconnect.isPending.value &&
              disconnect.variables.value?.platform_id === c.platform_id &&
              disconnect.variables.value?.subject === c.subject
            "
            @click="confirmDisconnect(c)"
          >
            <Unlink />{{ t('modules.canvas.disconnect') }}
          </Button>
        </li>
      </ul>
    </section>
  </div>
</template>
