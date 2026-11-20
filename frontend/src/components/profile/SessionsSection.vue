<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { LogOut, Monitor } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import IconButton from '@/components/common/IconButton.vue'
import { useAction } from '@/composables/action'
import { relativeTime } from '@/lib/format'

const { t, locale } = useI18n()
const sessions = useQuery({
  ...apiQuery('/v1/users/me/sessions'),
})
const invalidate: Resource[] = ['users']
const revoke = useAction(
  (id: string) =>
    unwrap(
      api.DELETE('/v1/users/me/sessions/{session_id}', { params: { path: { session_id: id } } }),
    ),
  { invalidate, success: () => t('profile.sessionEnded') },
)
const others = useAction(() => unwrap(api.DELETE('/v1/users/me/sessions')), {
  invalidate,
  success: () => t('profile.othersEnded'),
})

function device(agent: string) {
  const browser = /Edg\//.test(agent)
    ? 'Edge'
    : /Firefox\//.test(agent)
      ? 'Firefox'
      : /Chrome\//.test(agent)
        ? 'Chrome'
        : /Safari\//.test(agent)
          ? 'Safari'
          : ''
  const os = /Windows/.test(agent)
    ? 'Windows'
    : /Mac OS X/.test(agent)
      ? 'macOS'
      : /Android/.test(agent)
        ? 'Android'
        : /iPhone|iPad/.test(agent)
          ? 'iOS'
          : /Linux/.test(agent)
            ? 'Linux'
            : ''
  return [browser, os].filter(Boolean).join(' · ') || agent || '—'
}
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('profile.sessions') }}</h2>
        <p class="text-muted-foreground">{{ t('profile.sessionsHint') }}</p>
      </div>
      <Button
        variant="outline"
        size="sm"
        :disabled="(sessions.data.value?.length ?? 0) < 2"
        @click="others.mutate()"
      >
        <LogOut />{{ t('profile.signOutOthers') }}
      </Button>
    </header>
    <ul class="space-y-2">
      <li
        v-for="session in sessions.data.value"
        :key="session.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <Monitor class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="flex items-center gap-2 font-medium">
            {{ device(session.user_agent) }}
            <Badge v-if="session.current" variant="soft">{{ t('profile.thisDevice') }}</Badge>
          </p>
          <p class="text-muted-foreground text-xs">
            {{ session.ip }} · {{ session.method }} ·
            {{ t('profile.active', { when: relativeTime(session.seen_at, locale) }) }}
          </p>
        </div>
        <IconButton
          v-if="!session.current"
          :label="t('profile.endSession')"
          @click="revoke.mutate(session.id)"
        >
          <LogOut />
        </IconButton>
      </li>
    </ul>
  </section>
</template>
