<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { MailCheck, Megaphone, Plus } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { rolesQuery } from '@/api/query'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Checkbox from '@/components/ui/Checkbox.vue'
import DataTable from '@/components/ui/DataTable.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import Input from '@/components/ui/Input.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import Select from '@/components/ui/Select.vue'
import State from '@/components/ui/State.vue'
import Switch from '@/components/ui/Switch.vue'
import { useAction } from '@/composables/action'
import { toast } from '@/composables/toast'
import { usePaging } from '@/composables/urlState'
import { relativeTime } from '@/lib/format'

type Kind = Schemas['Audience']['kind']

const { t, locale } = useI18n()
const { page, pageSize, offset } = usePaging(20)

const { data, error, refetch } = useQuery({
  queryKey: ['announcements', offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/announcements', {
        params: { query: { limit: pageSize, offset: offset.value } },
      }),
    ),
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
const { data: found } = useQuery({
  queryKey: ['announcements', 'audience', () => draft.kind, search],
  queryFn: async () => {
    const query = { q: search.value, limit: 20 }
    if (draft.kind === 'teams') {
      const page = await unwrap(
        api.GET('/v1/teams', { params: { query: { ...query, all: true } } }),
      )
      return page.items.map(({ id, name }) => ({ id, label: name }))
    }
    const page = await unwrap(api.GET('/v1/users', { params: { query } }))
    return page.items.map(({ id, username, display_name }) => ({
      id,
      label: display_name ? `${display_name} (${username})` : username,
    }))
  },
  enabled: () => composing.value && (draft.kind === 'teams' || draft.kind === 'users'),
})
const choices = computed(() =>
  draft.kind === 'roles'
    ? (roles.value ?? []).map(({ name }) => ({ id: name, label: name }))
    : (found.value ?? []),
)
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
      <Button class="ml-auto" :loading="trial.isPending.value" @click="tryMail">
        <MailCheck />{{ t('plugins.notification.test') }}
      </Button>
      <Button variant="primary" @click="composing = true">
        <Plus />{{ t('plugins.notification.announce') }}
      </Button>
    </template>
    <template #cell-title="{ row }">
      <p class="font-medium">{{ row.title }}</p>
      <p class="text-muted line-clamp-2 whitespace-pre-line">{{ row.body }}</p>
    </template>
    <template #cell-audience="{ row }">
      {{ audienceOf(row.audience) }}
      <Badge v-if="row.email" class="ml-1">{{ t('plugins.notification.byEmail') }}</Badge>
    </template>
    <template #cell-recipients="{ row }">{{ row.recipients }}</template>
    <template #cell-when="{ row }">
      <span class="text-muted">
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
    <Field :label="t('plugins.notification.form.title')">
      <Input v-model="draft.title" required maxlength="200" />
    </Field>
    <Field :label="t('plugins.notification.form.body')">
      <textarea
        v-model="draft.body"
        rows="5"
        required
        maxlength="10000"
        class="control h-auto py-2"
      />
    </Field>
    <Field :label="t('plugins.notification.audience')">
      <Select
        v-model="draft.kind"
        :options="
          (['all', 'teams', 'roles', 'users'] as const).map((value) => ({
            value,
            label: t(`plugins.notification.audiences.${value}`),
          }))
        "
      />
    </Field>
    <div v-if="draft.kind !== 'all'" class="space-y-2">
      <SearchInput
        v-if="draft.kind !== 'roles'"
        v-model="search"
        :placeholder="t('plugins.notification.find')"
      />
      <ul class="border-line max-h-48 overflow-y-auto rounded-md border p-1">
        <li v-for="choice in choices" :key="choice.id">
          <label class="hover:bg-raised flex h-8 items-center gap-2.5 rounded px-2">
            <Checkbox
              :model-value="draft.ids.includes(choice.id)"
              @update:model-value="toggle(choice.id, $event)"
            />
            <span class="truncate">{{ choice.label }}</span>
          </label>
        </li>
      </ul>
      <p class="text-muted text-xs">
        {{ t('plugins.notification.chosen', draft.ids.length) }}
      </p>
    </div>
    <label class="flex items-center justify-between gap-4">
      <span class="text-[13px] font-medium">{{ t('plugins.notification.alsoEmail') }}</span>
      <Switch v-model="draft.email" />
    </label>
  </FormDialog>
</template>
