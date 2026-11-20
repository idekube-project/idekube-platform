<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { MailCheck, Megaphone, Plus } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { rolesQuery, apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import SearchInput from '@/components/common/SearchInput.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { toast } from '@/composables/toast'
import { usePaging } from '@/composables/urlState'
import { relativeTime } from '@/lib/format'

type Kind = Schemas['Audience']['kind']

const { t, locale } = useI18n()
const { page, pageSize, offset } = usePaging(20)

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/announcements', () => ({
    params: { query: { limit: pageSize, offset: offset.value } },
  })),
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'title', label: t('plugins.notification.form.title') },
  { key: 'audience', label: t('plugins.notification.audience'), class: 'hidden md:table-cell' },
  { key: 'recipients', label: t('plugins.notification.recipients'), class: 'hidden sm:table-cell' },
  { key: 'when', label: t('plugins.notification.when'), class: 'hidden lg:table-cell' },
])

const blank = () => ({
  title: '',
  body: '',
  kind: 'all' as Kind,
  ids: [] as string[],
  email: false,
})
const draft = reactive(blank())
const composing = ref(false)
const search = ref('')
watch(
  () => draft.kind,
  () => ((draft.ids = []), (search.value = '')),
)

// Who an announcement may go to: teams and people are found by name.
const { data: roles } = useQuery({ ...rolesQuery, enabled: () => draft.kind === 'roles' })
const { data: teams } = useQuery({
  ...apiQuery('/v1/teams', () => ({
    params: { query: { q: search.value, limit: 20, all: true } },
  })),
  enabled: () => composing.value && draft.kind === 'teams',
})
const { data: users } = useQuery({
  ...apiQuery('/v1/users', () => ({ params: { query: { q: search.value, limit: 20 } } })),
  enabled: () => composing.value && draft.kind === 'users',
})
const choices = computed(() => {
  switch (draft.kind) {
    case 'roles':
      return (roles.value ?? []).map(({ name }) => ({ id: name, label: name }))
    case 'teams':
      return (teams.value?.items ?? []).map(({ id, name }) => ({ id, label: name }))
    case 'users':
      return (users.value?.items ?? []).map(({ id, username, display_name }) => ({
        id,
        label: display_name ? `${display_name} (${username})` : username,
      }))
  }
  return []
})
const toggle = (id: string, on: boolean | 'indeterminate') =>
  (draft.ids = on === true ? [...draft.ids, id] : draft.ids.filter((x) => x !== id))

const announce = useAction(
  () =>
    unwrap(
      api.POST('/v1/announcements', {
        body: {
          title: draft.title,
          body: draft.body,
          email: draft.email,
          audience: { kind: draft.kind, ids: draft.kind === 'all' ? [] : draft.ids },
        },
      }),
    ),
  {
    invalidate: ['announcements', 'notifications'],
    success: () => t('plugins.notification.announced'),
    done: () => {
      composing.value = false
      Object.assign(draft, blank())
    },
  },
)

const trial = useAction(() => unwrap(api.POST('/v1/notifications/test')), {
  invalidate: ['notifications'],
})
function tryMail() {
  trial.mutate(undefined, {
    onSuccess: ({ queued }) =>
      queued
        ? toast.success(t('plugins.notification.testQueued'))
        : toast.error(t('plugins.notification.testNotQueued')),
  })
}

const audienceOf = (a: Schemas['Audience']) =>
  a.kind === 'all'
    ? t('plugins.notification.audiences.all')
    : t(`plugins.notification.audiences.${a.kind}Count`, a.ids?.length ?? 0)
</script>

<template>
  <DataTable
    v-model:page="page"
    :columns
    :rows="data?.items"
    :row-key="(a) => a.id"
    :row-label="(a) => a.title"
    :total="data?.total ?? 0"
    :page-size
    :error
    @retry="refetch()"
  >
    <template #toolbar>
      <Button variant="outline" class="ml-auto" :loading="trial.isPending.value" @click="tryMail">
        <MailCheck />{{ t('plugins.notification.test') }}
      </Button>
      <Button @click="composing = true"> <Plus />{{ t('plugins.notification.announce') }} </Button>
    </template>
    <template #cell-title="{ row }">
      <p class="font-medium">{{ row.title }}</p>
      <p class="text-muted-foreground line-clamp-2 whitespace-pre-line">{{ row.body }}</p>
    </template>
    <template #cell-audience="{ row }">
      {{ audienceOf(row.audience) }}
      <Badge v-if="row.email" variant="muted" class="ml-1">{{
        t('plugins.notification.byEmail')
      }}</Badge>
    </template>
    <template #cell-recipients="{ row }">{{ row.recipients }}</template>
    <template #cell-when="{ row }">
      <span class="text-muted-foreground">
        {{ relativeTime(row.created_at, locale) }} · {{ row.author_name }}
      </span>
    </template>
    <template #empty>
      <State :icon="Megaphone" :title="t('plugins.notification.noAnnouncements')" />
    </template>
  </DataTable>

  <FormDialog
    v-model:open="composing"
    :title="t('plugins.notification.announce')"
    :action="t('plugins.notification.send')"
    :loading="announce.isPending.value"
    @submit="announce.mutate()"
  >
    <FormField :label="t('plugins.notification.form.title')">
      <Input v-model="draft.title" required maxlength="200" />
    </FormField>
    <FormField :label="t('plugins.notification.form.body')">
      <Textarea v-model="draft.body" rows="5" required maxlength="10000" />
    </FormField>
    <FormField :label="t('plugins.notification.audience')">
      <OptionSelect
        v-model="draft.kind"
        :options="
          (['all', 'teams', 'roles', 'users'] as const).map((value) => ({
            value,
            label: t(`plugins.notification.audiences.${value}`),
          }))
        "
      />
    </FormField>
    <div v-if="draft.kind !== 'all'" class="space-y-2">
      <SearchInput
        v-if="draft.kind !== 'roles'"
        v-model="search"
        :placeholder="t('plugins.notification.find')"
      />
      <ul class="border-border max-h-48 overflow-y-auto rounded-md border p-1">
        <li v-for="choice in choices" :key="choice.id">
          <label class="hover:bg-accent flex h-8 items-center gap-2.5 rounded px-2">
            <Checkbox
              :model-value="draft.ids.includes(choice.id)"
              @update:model-value="toggle(choice.id, $event)"
            />
            <span class="truncate">{{ choice.label }}</span>
          </label>
        </li>
      </ul>
      <p class="text-muted-foreground text-xs">
        {{ t('plugins.notification.chosen', draft.ids.length) }}
      </p>
    </div>
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('plugins.notification.alsoEmail') }}</span>
      <Switch v-model="draft.email" />
    </label>
  </FormDialog>
</template>
