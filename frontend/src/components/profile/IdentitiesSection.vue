<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Link2, Unlink } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { metaQuery, apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { reauthenticated } from '@/composables/reauth'
import { dateTime } from '@/lib/format'

const { t, locale } = useI18n()
const { data: meta } = useQuery(metaQuery)
const linked = useQuery({
  ...apiQuery('/v1/users/me/identities'),
})
const rows = computed(() =>
  (meta.value?.auth.providers ?? []).map((p) => ({
    ...p,
    identity: linked.data.value?.find((i) => i.provider === p.name),
  })),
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
</script>

<template>
  <section v-if="rows.length" class="border-border bg-card space-y-3 rounded-xl border p-5">
    <h2 class="text-base font-semibold">{{ t('profile.identities') }}</h2>
    <p class="text-muted-foreground">{{ t('profile.identitiesHint') }}</p>
    <ul class="space-y-2">
      <li
        v-for="row in rows"
        :key="row.name"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <div class="min-w-0 flex-1">
          <p class="font-medium">{{ row.display_name || row.name }}</p>
          <p v-if="row.identity" class="text-muted-foreground text-xs">
            {{ t('profile.linkedSince', { when: dateTime(row.identity.linked_at, locale) }) }}
          </p>
        </div>
        <Button v-if="row.identity" variant="outline" size="sm" @click="unlink.mutate(row.name)"
          ><Unlink />{{ t('profile.unlink') }}</Button
        >
        <Button
          v-else
          variant="outline"
          size="sm"
          :loading="link.isPending.value && link.variables.value === row.name"
          @click="link.mutate(row.name)"
        >
          <Link2 />{{ t('profile.link') }}
        </Button>
      </li>
    </ul>
  </section>
</template>
