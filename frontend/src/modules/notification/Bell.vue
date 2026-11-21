<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { Bell } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, queriesOf } from '@/api/query'
import { Button } from '@/components/ui/button'
import IconButton from '@/components/common/IconButton.vue'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { relativeTime } from '@/lib/format'
import { useNotificationText, type Notification } from './text'

const { t, locale } = useI18n()
const router = useRouter()
const queryClient = useQueryClient()
const text = useNotificationText()
const open = ref(false)

const { data: unread } = useQuery({
  ...apiQuery('/v1/notifications/unread'),
  refetchInterval: 60_000,
})
const count = computed(() => unread.value?.count ?? 0)
const { data: latest } = useQuery({
  ...apiQuery('/v1/notifications', () => ({ params: { query: { limit: 8 } } })),
  enabled: open,
})

async function read(body: { ids?: number[]; all?: boolean }) {
  await unwrap(api.POST('/v1/notifications/read', { body }))
  await queryClient.invalidateQueries(queriesOf('notifications'))
}

async function follow(n: Notification) {
  open.value = false
  if (!n.read_at) await read({ ids: [n.id] })
  router.push(n.link || { name: 'notifications' })
}
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <IconButton
        class="relative"
        :label="count ? t('modules.notification.unread', count) : t('modules.notification.inbox')"
      >
        <Bell />
        <span
          v-if="count"
          class="bg-destructive text-destructive-foreground absolute top-1 right-1 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] leading-none font-semibold"
          aria-hidden="true"
        >
          {{ count > 99 ? '99+' : count }}
        </span>
      </IconButton>
    </PopoverTrigger>
    <PopoverContent align="end" class="w-80 p-0">
      <header class="border-border flex h-11 items-center justify-between border-b px-3">
        <h2 class="font-semibold">{{ t('modules.notification.inbox') }}</h2>
        <Button v-if="count" size="sm" variant="ghost" @click="read({ all: true })">
          {{ t('modules.notification.readAll') }}
        </Button>
      </header>
      <ul class="max-h-96 overflow-y-auto">
        <li v-for="n in latest?.items" :key="n.id">
          <button
            class="hover:bg-accent flex w-full gap-2.5 px-3 py-2.5 text-left"
            @click="follow(n)"
          >
            <span
              class="mt-1.5 size-2 shrink-0 rounded-full"
              :class="n.read_at ? 'bg-transparent' : 'bg-primary'"
              aria-hidden="true"
            />
            <span class="min-w-0 flex-1">
              <span class="block truncate" :class="!n.read_at && 'font-medium'">
                {{ text(n).title }}
              </span>
              <span class="text-muted-foreground line-clamp-2 text-xs">{{ text(n).body }}</span>
              <span class="text-muted-foreground text-xs">{{
                relativeTime(n.created_at, locale)
              }}</span>
            </span>
          </button>
        </li>
        <li
          v-if="latest && !latest.items.length"
          class="text-muted-foreground px-3 py-8 text-center"
        >
          {{ t('modules.notification.empty') }}
        </li>
      </ul>
      <footer class="border-border border-t p-1">
        <RouterLink
          :to="{ name: 'notifications' }"
          class="hover:bg-accent flex h-8 items-center justify-center rounded-sm text-sm"
          @click="open = false"
        >
          {{ t('modules.notification.seeAll') }}
        </RouterLink>
      </footer>
    </PopoverContent>
  </Popover>
</template>
