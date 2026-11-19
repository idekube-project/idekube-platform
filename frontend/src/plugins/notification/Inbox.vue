<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { Bell } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import Button from '@/components/ui/Button.vue'
import DataTable from '@/components/ui/DataTable.vue'
import Segmented from '@/components/ui/Segmented.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { useFilter, usePaging } from '@/composables/urlState'
import { relativeTime } from '@/lib/format'
import { useNotificationText, type Notification } from './text'

const { t, locale } = useI18n()
const router = useRouter()
const text = useNotificationText()
const show = useFilter('show')
const unread = computed({
  get: () => (show.value === 'unread' ? 'unread' : 'all'),
  set: (value) => (show.value = value === 'unread' ? value : ''),
})
const { page, pageSize, offset } = usePaging(30)

const { data, error, refetch } = useQuery({
  queryKey: ['notifications', 'inbox', unread, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/notifications', {
        params: {
          query: { unread: unread.value === 'unread', limit: pageSize, offset: offset.value },
        },
      }),
    ),
  placeholderData: keepPreviousData,
})

const read = useAction(
  (body: { ids?: number[]; all?: boolean }) => unwrap(api.POST('/v1/notifications/read', { body })),
  { invalidate: ['notifications'] },
)

function follow(n: Notification) {
  if (!n.read_at) read.mutate({ ids: [n.id] })
  if (n.link && n.link !== '/notifications') router.push(n.link)
}

const columns = computed(() => [
  { key: 'message', label: t('plugins.notification.message') },
  { key: 'when', label: t('plugins.notification.when'), class: 'hidden w-32 sm:table-cell' },
])
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(n) => String(n.id)"
    :row-label="(n) => text(n).title"
    :total="data?.total ?? 0"
    :page-size
    :error
    clickable
    @retry="refetch()"
    @open="follow"
  >
    <template #toolbar>
      <Segmented
        v-model="unread"
        :label="t('plugins.notification.show')"
        :options="[
          { value: 'all', label: t('plugins.notification.all') },
          { value: 'unread', label: t('plugins.notification.unreadOnly') },
        ]"
      />
      <Button class="ml-auto" :loading="read.isPending.value" @click="read.mutate({ all: true })">
        {{ t('plugins.notification.readAll') }}
      </Button>
    </template>
    <template #cell-message="{ row }">
      <div class="flex gap-2.5">
        <span
          class="mt-1.5 size-2 shrink-0 rounded-full"
          :class="row.read_at ? 'bg-transparent' : 'bg-brand'"
          aria-hidden="true"
        />
        <div class="min-w-0">
          <p :class="!row.read_at && 'font-medium'">{{ text(row).title }}</p>
          <p class="text-muted whitespace-pre-line">{{ text(row).body }}</p>
        </div>
      </div>
    </template>
    <template #cell-when="{ row }">
      <span class="text-muted">{{ relativeTime(row.created_at, locale) }}</span>
    </template>
    <template #empty>
      <State :icon="Bell" :title="t('plugins.notification.empty')" />
    </template>
  </DataTable>
</template>
