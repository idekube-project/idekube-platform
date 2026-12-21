<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { MailCheck, Megaphone, Plus } from 'lucide-vue-next'
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, metaQuery, rolesQuery } from '@/api/query'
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
import UserPicker, { type Picked } from '@/components/UserPicker.vue'
import Webhooks from './Webhooks.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { toast } from '@/composables/toast'
import { usePaging } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'

type Kind = Schemas['Audience']['kind']

const { t, te, locale } = useI18n()
const { can } = useMe()
const { page, pageSize, offset } = usePaging(20)
const { data: meta } = useQuery(metaQuery)
const emailDisabled = computed(() => meta.value !== undefined && !meta.value.notification.email)

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/announcements', () => ({
    params: { query: { limit: pageSize, offset: offset.value } },
  })),
  placeholderData: keepPreviousData,
  refetchInterval: ({ state }) =>
    state.data?.items.some(({ status }) => status && status !== 'sent') ? 2000 : false,
})

const columns = computed(() => [
  { key: 'title', label: t('modules.notification.form.title') },
  { key: 'audience', label: t('modules.notification.audience'), class: 'hidden md:table-cell' },
  { key: 'recipients', label: t('modules.notification.recipients'), class: 'hidden sm:table-cell' },
  { key: 'when', label: t('modules.notification.when'), class: 'hidden lg:table-cell' },
])

const blank = () => ({
  title: '',
  body: '',
  kind: 'all' as Kind,
  ids: [] as string[],
  people: [] as Picked[],
  email: false,
})
const draft = reactive(blank())
const composing = ref(false)
const search = ref('')
watch(
  () => draft.kind,
  () => ((draft.ids = []), (draft.people = []), (search.value = '')),
)
watch(
  emailDisabled,
  (off) => {
    if (off) draft.email = false
  },
  { immediate: true },
)
// People chosen elsewhere, e.g. on the Users page, come to be told.
const handed = (history.state as { notify?: Picked[] } | null)?.notify
if (handed?.length) {
  Object.assign(draft, { kind: 'users', people: handed })
  // After the watch above has run for the change of kind.
  void nextTick(() => ((draft.people = handed), (composing.value = true)))
  history.replaceState({ ...history.state, notify: undefined }, '')
}

// Who an announcement may go to: teams are found by name, people as on the
// Users page.
const canReadRoles = computed(() => can('role:read'))
const audienceKinds = computed(
  () =>
    ['all', 'teams', ...(canReadRoles.value ? (['roles'] as const) : []), 'tags', 'users'] as const,
)
const rolesQueryState = useQuery({
  ...rolesQuery,
  enabled: () => composing.value && draft.kind === 'roles' && canReadRoles.value,
})
const tagsQueryState = useQuery({
  ...apiQuery('/v1/users/tags'),
  enabled: () => composing.value && draft.kind === 'tags',
})
const teamsQueryState = useQuery({
  ...apiQuery('/v1/teams', () => ({
    params: { query: { q: search.value, limit: 20, all: true } },
  })),
  enabled: () => composing.value && draft.kind === 'teams',
})
const roleLabel = (name: string) => (te(`roles.names.${name}`) ? t(`roles.names.${name}`) : name)
const choices = computed(() => {
  switch (draft.kind) {
    case 'roles':
      return (rolesQueryState.data.value ?? []).map(({ name }) => ({
        id: name,
        label: roleLabel(name),
      }))
    case 'teams':
      return (teamsQueryState.data.value?.items ?? []).map(({ id, name }) => ({ id, label: name }))
    case 'tags':
      return (tagsQueryState.data.value ?? []).map(({ tag, accounts }) => ({
        id: tag,
        label: `${tag} (${accounts})`,
      }))
  }
  return []
})
const choicesLoading = computed(
  () =>
    (draft.kind === 'roles' && rolesQueryState.isPending.value) ||
    (draft.kind === 'tags' && tagsQueryState.isPending.value) ||
    (draft.kind === 'teams' && teamsQueryState.isPending.value),
)
const choicesError = computed(() =>
  draft.kind === 'roles'
    ? rolesQueryState.error.value
    : draft.kind === 'tags'
      ? tagsQueryState.error.value
      : draft.kind === 'teams'
        ? teamsQueryState.error.value
        : null,
)
const noRecipients = computed(
  () =>
    (draft.kind === 'users' && draft.people.length === 0) ||
    (draft.kind !== 'all' && draft.kind !== 'users' && draft.ids.length === 0),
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
          email: emailDisabled.value ? false : draft.email,
          audience: {
            kind: draft.kind,
            ids:
              draft.kind === 'all'
                ? []
                : draft.kind === 'users'
                  ? draft.people.map(({ id }) => id)
                  : draft.ids,
          },
        },
      }),
    ),
  {
    invalidate: ['announcements', 'notifications'],
    success: () => t('modules.notification.announced'),
    done: () => {
      composing.value = false
      Object.assign(draft, blank())
    },
  },
)

function submitAnnouncement() {
  if (noRecipients.value) return
  announce.mutate()
}

const trial = useAction(() => unwrap(api.POST('/v1/notifications/test')), {
  invalidate: ['notifications'],
})
function tryMail() {
  trial.mutate(undefined, {
    onSuccess: ({ queued }) =>
      queued
        ? toast.success(t('modules.notification.testQueued'))
        : toast.error(t('modules.notification.testNotQueued')),
  })
}

const audienceOf = (a: Schemas['Audience']) =>
  a.kind === 'all'
    ? t('modules.notification.audiences.all')
    : t(`modules.notification.audiences.${a.kind}Count`, a.ids?.length ?? 0)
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
        <MailCheck />{{ t('modules.notification.test') }}
      </Button>
      <Button @click="composing = true"> <Plus />{{ t('modules.notification.announce') }} </Button>
    </template>
    <template #cell-title="{ row }">
      <p class="font-medium">{{ row.title }}</p>
      <p class="text-muted-foreground line-clamp-2 whitespace-pre-line">{{ row.body }}</p>
    </template>
    <template #cell-audience="{ row }">
      {{ audienceOf(row.audience) }}
      <Badge v-if="row.email" variant="muted" class="ml-1">{{
        t('modules.notification.byEmail')
      }}</Badge>
    </template>
    <template #cell-recipients="{ row }">
      <span v-if="row.status && row.status !== 'sent'" role="status">{{
        t('modules.notification.delivering')
      }}</span>
      <span v-else>{{ row.recipients }}</span>
    </template>
    <template #cell-when="{ row }">
      <span class="text-muted-foreground">
        {{ relativeTime(row.created_at, locale) }} · {{ row.author_name }}
      </span>
    </template>
    <template #empty>
      <State :icon="Megaphone" :title="t('modules.notification.noAnnouncements')" />
    </template>
  </DataTable>
  <Webhooks v-if="can('settings:read')" class="mt-4" />

  <FormDialog
    v-model:open="composing"
    :title="t('modules.notification.announce')"
    :action="t('modules.notification.send')"
    :loading="announce.isPending.value"
    :disabled="noRecipients"
    @submit="submitAnnouncement"
  >
    <FormField :label="t('modules.notification.form.title')">
      <Input v-model="draft.title" required maxlength="200" />
    </FormField>
    <FormField :label="t('modules.notification.form.body')">
      <Textarea v-model="draft.body" rows="5" required maxlength="10000" />
    </FormField>
    <FormField :label="t('modules.notification.audience')">
      <OptionSelect
        v-model="draft.kind"
        :options="
          audienceKinds.map((value) => ({
            value,
            label: t(`modules.notification.audiences.${value}`),
          }))
        "
      />
    </FormField>
    <UserPicker v-if="draft.kind === 'users'" v-model="draft.people" />
    <div v-else-if="draft.kind !== 'all'" class="space-y-2">
      <SearchInput
        v-if="draft.kind === 'teams'"
        v-model="search"
        :placeholder="t('modules.notification.find')"
      />
      <ul class="border-border max-h-48 overflow-y-auto rounded-md border p-1">
        <li v-if="choicesLoading" class="text-muted-foreground px-2 py-3 text-center text-xs">
          {{ t('common.loading') }}
        </li>
        <li v-else-if="choicesError" class="text-destructive px-2 py-3 text-center text-xs">
          {{ errorText(choicesError) }}
        </li>
        <li v-else-if="!choices.length" class="text-muted-foreground px-2 py-3 text-center text-xs">
          {{ t('modules.notification.noChoices') }}
        </li>
        <li v-for="choice in choices" v-else :key="choice.id">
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
        {{ t('modules.notification.chosen', draft.ids.length) }}
      </p>
    </div>
    <div class="space-y-1">
      <label class="flex items-center justify-between gap-4" :class="emailDisabled && 'opacity-60'">
        <span class="text-[13px] font-medium">{{ t('modules.notification.alsoEmail') }}</span>
        <Switch v-model="draft.email" :disabled="emailDisabled" />
      </label>
      <p v-if="emailDisabled" class="text-muted-foreground text-xs">
        {{ t('modules.notification.noMailServer') }}
      </p>
    </div>
  </FormDialog>
</template>
