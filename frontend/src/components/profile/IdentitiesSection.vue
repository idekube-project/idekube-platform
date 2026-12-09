<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Link2, Unlink } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { metaQuery, apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const { me } = useMe()
const impersonating = computed(() => !!me.value?.impersonator)
const { data: meta } = useQuery(metaQuery)
const linked = useQuery({
  ...apiQuery('/v1/users/me/identities'),
})

const rows = computed(() => {
  const configured = meta.value?.auth.providers ?? []
  const configuredNames = new Set(configured.map((p) => p.name))
  const byProvider = new Map((linked.data.value ?? []).map((i) => [i.provider, i]))
  const list = configured.map((p) => ({
    name: p.name,
    display_name: p.display_name || p.name,
    removed: false,
    identity: byProvider.get(p.name),
  }))
  for (const identity of linked.data.value ?? []) {
    if (!configuredNames.has(identity.provider)) {
      list.push({
        name: identity.provider,
        display_name: identity.display_name || identity.provider,
        removed: true,
        identity,
      })
    }
  }
  return list
})

const isLastSignIn = computed(
  () => !me.value?.has_password && (linked.data.value?.length ?? 0) <= 1,
)

const path = (name: string) => ({ params: { path: { provider: name } } })
const link = useAction(
  async (name: string) => {
    const { url } = await reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/identities/{provider}', path(name))),
    )
    window.location.assign(url)
  },
  { invalidate: [] },
)
const unlink = useAction(
  (name: string) =>
    reauthenticated(() => unwrap(api.DELETE('/v1/users/me/identities/{provider}', path(name)))),
  { invalidate: ['users'], success: () => t('profile.unlinked') },
)

async function confirmUnlink(name: string, label: string) {
  if (isLastSignIn.value) return
  const confirmed = await confirm({
    title: t('profile.unlinkTitle', { provider: label }),
    body: t('profile.unlinkBody', { provider: label }),
    action: t('profile.unlink'),
  })
  if (confirmed) unlink.mutate(name)
}
</script>

<template>
  <section
    v-if="rows.length || linked.isPending.value || linked.error.value"
    class="border-border bg-card space-y-3 rounded-xl border p-5"
  >
    <h2 class="text-base font-semibold">{{ t('profile.identities') }}</h2>
    <p class="text-muted-foreground">{{ t('profile.identitiesHint') }}</p>
    <div v-if="linked.isPending.value && !linked.data.value" class="space-y-2" aria-busy="true">
      <Skeleton class="h-12 w-full rounded-md" />
    </div>
    <div v-else-if="linked.error.value" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(linked.error.value) }}</p>
      <Button variant="outline" size="sm" @click="linked.refetch()">{{ t('common.retry') }}</Button>
    </div>
    <template v-else-if="rows.length">
      <ul class="space-y-2">
        <li
          v-for="row in rows"
          :key="row.name"
          class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
        >
          <div class="min-w-0 flex-1">
            <p class="flex items-center gap-2 font-medium">
              <span class="truncate">{{ row.display_name }}</span>
              <Badge v-if="row.removed" variant="muted">{{ t('profile.providerRemoved') }}</Badge>
            </p>
            <p v-if="row.identity" class="text-muted-foreground text-xs">
              {{ t('profile.linkedSince', { when: dateTime(row.identity.linked_at, locale) }) }}
            </p>
          </div>
          <Button
            v-if="row.identity"
            variant="outline"
            size="sm"
            :title="isLastSignIn ? t('profile.lastSignInHint') : undefined"
            :loading="unlink.isPending.value && unlink.variables.value === row.name"
            :disabled="impersonating || isLastSignIn || unlink.isPending.value"
            @click="confirmUnlink(row.name, row.display_name)"
          >
            <Unlink />{{ t('profile.unlink') }}
          </Button>
          <Button
            v-else
            variant="outline"
            size="sm"
            :loading="link.isPending.value && link.variables.value === row.name"
            :disabled="impersonating || link.isPending.value"
            @click="link.mutate(row.name)"
          >
            <Link2 />{{ t('profile.link') }}
          </Button>
        </li>
      </ul>
      <p v-if="isLastSignIn && linked.data.value?.length" class="text-muted-foreground text-xs">
        {{ t('profile.lastSignInHint') }}
      </p>
    </template>
  </section>
</template>
