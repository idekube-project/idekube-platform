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
import { Skeleton } from '@/components/ui/skeleton'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'
import { useNotificationText, type Notification } from './text'

const { t, locale } = useI18n()
const router = useRouter()
const queryClient = useQueryClient()
const text = useNotificationText()
const open = ref(false)
const markingAll = ref(false)

const { data: unread } = useQuery({
  ...apiQuery('/v1/notifications/unread'),
  refetchInterval: 60_000,
})
const count = computed(() => unread.value?.count ?? 0)
const latest = useQuery({
  ...apiQuery('/v1/notifications', () => ({ params: { query: { limit: 8 } } })),
  enabled: open,
})

async function read(body: { ids?: number[]; all?: boolean }) {
  try {
    await unwrap(api.POST('/v1/notifications/read', { body }))
    await queryClient.invalidateQueries(queriesOf('notifications'))
  } catch (error) {
    toast.error(errorText(error))
  }
}

async function readAll() {
  if (markingAll.value) return
  markingAll.value = true
  try {
    await read({ all: true })
  } finally {
    markingAll.value = false
  }
}

async function follow(n: Notification) {
  open.value = false
  if (!n.read_at) await read({ ids: [n.id] })
  void router.push(n.link || { name: 'notifications' })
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
        <Button v-if="count" size="sm" variant="ghost" :loading="markingAll" @click="readAll">
          {{ t('modules.notification.readAll') }}
        </Button>
      </header>
      <div
        v-if="latest.isPending.value && !latest.data.value"
        class="space-y-2 p-3"
        aria-busy="true"
      >
        <Skeleton v-for="n in 3" :key="n" class="h-12 w-full rounded-md" />
      </div>
      <div
        v-else-if="latest.error.value && !latest.data.value"
        class="space-y-2 px-3 py-6 text-center text-sm"
      >
        <p class="text-destructive">{{ errorText(latest.error.value) }}</p>
        <Button variant="outline" size="sm" @click="latest.refetch()">
          {{ t('common.retry') }}
        </Button>
      </div>
      <ul v-else class="max-h-96 overflow-y-auto">
        <li v-for="n in latest.data.value?.items" :key="n.id">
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
          v-if="latest.data.value && !latest.data.value.items.length"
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
