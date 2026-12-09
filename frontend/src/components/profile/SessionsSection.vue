<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { LogOut, Monitor } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, metaQuery, type Resource } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import IconButton from '@/components/common/IconButton.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'

type Session = Schemas['Session']

const { t, locale } = useI18n()
const { me } = useMe()
const impersonating = computed(() => !!me.value?.impersonator)
const { data: meta } = useQuery(metaQuery)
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

const methodKeys: Record<string, string> = {
  password: 'profile.sessionMethods.password',
  'password+totp': 'profile.sessionMethods.passwordTotp',
  'password+webauthn': 'profile.sessionMethods.passwordWebauthn',
  'password+recovery': 'profile.sessionMethods.passwordRecovery',
  impersonation: 'profile.sessionMethods.impersonation',
}
function methodLabel(method: string) {
  const key = methodKeys[method]
  if (key) return t(key)
  const provider = meta.value?.auth.providers.find((p) => p.name === method)
  return provider?.display_name || method
}

async function confirmRevoke(session: Session) {
  const confirmed = await confirm({
    title: t('profile.endSessionTitle'),
    body: t('profile.endSessionBody', { device: device(session.user_agent), ip: session.ip }),
    action: t('profile.endSession'),
  })
  if (confirmed) revoke.mutate(session.id)
}

async function confirmOthers() {
  const confirmed = await confirm({
    title: t('profile.signOutOthersTitle'),
    body: t('profile.signOutOthersBody'),
    action: t('profile.signOutOthers'),
  })
  if (confirmed) others.mutate()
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
        :loading="others.isPending.value"
        :disabled="impersonating || (sessions.data.value?.length ?? 0) < 2"
        @click="confirmOthers"
      >
        <LogOut />{{ t('profile.signOutOthers') }}
      </Button>
    </header>
    <div v-if="sessions.isPending.value && !sessions.data.value" class="space-y-2" aria-busy="true">
      <Skeleton v-for="n in 2" :key="n" class="h-12 w-full rounded-md" />
    </div>
    <div v-else-if="sessions.error.value" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(sessions.error.value) }}</p>
      <Button variant="outline" size="sm" @click="sessions.refetch()">
        {{ t('common.retry') }}
      </Button>
    </div>
    <p v-else-if="!sessions.data.value?.length" class="text-muted-foreground">
      {{ t('profile.noSessions') }}
    </p>
    <ul v-else class="space-y-2">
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
            {{ session.ip }} · {{ methodLabel(session.method) }} ·
            {{ t('profile.active', { when: relativeTime(session.seen_at, locale) }) }}
          </p>
        </div>
        <IconButton
          v-if="!session.current"
          :label="t('profile.endSession')"
          :loading="revoke.isPending.value && revoke.variables.value === session.id"
          :disabled="impersonating || revoke.isPending.value"
          @click="confirmRevoke(session)"
        >
          <LogOut />
        </IconButton>
      </li>
    </ul>
  </section>
</template>
