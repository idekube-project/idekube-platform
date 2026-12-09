<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import {
  Ban,
  CircleCheck,
  Megaphone,
  Pencil,
  Plus,
  Tag,
  Trash2,
  Users,
  VenetianMask,
} from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { rolesQuery, apiQuery } from '@/api/query'
import Avatar from '@/components/profile/Avatar.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import Segmented from '@/components/common/Segmented.vue'
import { Input } from '@/components/ui/input'
import IconButton from '@/components/common/IconButton.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { reportBatch, useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useImpersonation } from '@/composables/impersonation'
import { useMe } from '@/composables/me'
import { useFilter, usePaging } from '@/composables/urlState'
import { relativeTime } from '@/lib/format'

type User = Schemas['UserOut']
type BatchAction = Schemas['UserBatch']['action']

const { t, te, locale } = useI18n()
const { me, can } = useMe()
const writable = computed(() => can('user:write'))
const { actAs } = useImpersonation()
// Acting as someone is for whoever may, as an account other than theirs
// that is active; the platform checks the rest.
const actable = (user: User) =>
  can('user:impersonate') &&
  user.status === 'active' &&
  user.id !== me.value?.id &&
  !me.value?.impersonator
const canReadRoles = computed(() => can('role:read'))
const { data: roles } = useQuery({ ...rolesQuery, enabled: canReadRoles })

const q = useFilter('q')
const role = useFilter('role')
const status = useFilter('status')
const tag = useFilter('tag')
const { data: knownTags } = useQuery({
  ...apiQuery('/v1/users/tags'),
  enabled: writable,
})
const { page, pageSize, offset } = usePaging()

const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/users', () => ({
    params: {
      query: {
        q: q.value || undefined,
        role: role.value || undefined,
        status: status.value || undefined,
        tag: tag.value ? [tag.value] : undefined,
        limit: pageSize,
        offset: offset.value,
      },
    },
  })),
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'user', label: t('user.user') },
  { key: 'role', label: t('user.roles') },
  { key: 'status', label: t('common.status') },
  { key: 'login', label: t('user.lastLogin'), class: 'hidden md:table-cell' },
])
const statusLabel = (value: string) =>
  te(`user.status.${value}`) ? t(`user.status.${value}`) : value
const statusTone = (value: string) =>
  value === 'active' ? 'soft' : value === 'deleting' ? 'info' : 'muted'

const roleName = (name: string) => (te(`roles.names.${name}`) ? t(`roles.names.${name}`) : name)
// Everyone holds the default role: it says something only on its own.
const shownRoles = (user: User) =>
  user.roles.length > 1 ? user.roles.filter((name) => name !== 'user') : user.roles
const manageable = (user: User) => user.status !== 'deleting' && user.id !== me.value?.id

const selected = ref<string[]>([])
const nameOf = (id: string) => data.value?.items.find((user) => user.id === id)?.username ?? id
const batch = useAction(
  async ({ ids, action }: { ids: string[]; action: BatchAction }) => {
    const result = await unwrap(api.POST('/v1/users/batch', { body: { ids, action } }))
    reportBatch(result, `user.${action}`, nameOf)
    if (action === 'delete') selected.value = selected.value.filter((id) => id in result.failed)
  },
  { invalidate: ['users'] },
)
async function setStatus(ids: string[], action: 'enable' | 'disable') {
  const confirmed = await confirm({
    title: t(action === 'disable' ? 'user.disableTitle' : 'user.enableTitle', ids.length),
    body: `${ids.map(nameOf).join(', ')}\n\n${t(action === 'disable' ? 'user.disableBody' : 'user.enableBody')}`,
    action: t(action === 'disable' ? 'user.disable' : 'user.enable'),
  })
  if (confirmed) batch.mutate({ ids, action })
}
async function remove(ids: string[]) {
  const confirmed = await confirm({
    title: t('user.deleteTitle', ids.length),
    body: `${ids.map(nameOf).join(', ')}\n\n${t('user.deleteBody')}`,
    action: t('user.delete', ids.length),
  })
  if (confirmed) batch.mutate({ ids, action: 'delete' })
}

function resetFilters() {
  q.value = ''
  role.value = ''
  status.value = ''
  tag.value = ''
}

// Telling the accounts selected: the announcement is written where
// announcements are, with them as its audience.
const router = useRouter()
function notify() {
  const shown = new Map((data.value?.items ?? []).map((u) => [u.id, u]))
  const notify = selected.value.map((id) => {
    const u = shown.get(id)
    // One chosen on another page is shown by the start of its id.
    const label = u
      ? u.display_name
        ? `${u.display_name} (${u.username})`
        : u.username
      : id.slice(0, 8)
    return { id, label }
  })
  void router.push({ name: 'announcements', state: { notify } })
}

// Tagging the accounts selected: one tag, added or removed.
const tagging = reactive({ open: false, tag: '', action: 'tag' as 'tag' | 'untag' })
const tagSelected = useAction(
  async () => {
    const { tag: name, action } = tagging
    const result = await unwrap(
      api.POST('/v1/users/batch', { body: { ids: selected.value, action, tag: name } }),
    )
    reportBatch(result, `user.${action}`, nameOf)
  },
  { invalidate: ['users'], done: () => Object.assign(tagging, { open: false, tag: '' }) },
)
</script>

<template>
  <DataTable
    v-model:page="page"
    v-model:selected="selected"
    :columns
    :rows="data?.items"
    :row-key="(user) => user.id"
    :row-label="(user) => user.username"
    :total="data?.total ?? 0"
    :page-size
    :error
    :filtered="!!(q || role || status || tag)"
    :selectable="writable"
    :can-select="manageable"
    @retry="refetch()"
    @reset="resetFilters"
  >
    <template #toolbar>
      <SearchInput v-model="q" :placeholder="t('user.search')" />
      <div v-if="canReadRoles" class="w-36">
        <OptionSelect
          v-model="role"
          :aria-label="t('user.roles')"
          :options="[
            { value: '', label: t('user.anyRole') },
            ...(roles ?? []).map(({ name }) => ({ value: name, label: roleName(name) })),
          ]"
        />
      </div>
      <div class="w-36">
        <OptionSelect
          v-model="status"
          :aria-label="t('common.status')"
          :options="[
            { value: '', label: t('user.anyStatus') },
            { value: 'active', label: t('user.status.active') },
            { value: 'disabled', label: t('user.status.disabled') },
            { value: 'deleting', label: t('user.status.deleting') },
          ]"
        />
      </div>
      <div v-if="writable && knownTags?.length" class="w-36">
        <OptionSelect
          v-model="tag"
          :aria-label="t('user.tags')"
          :options="[
            { value: '', label: t('user.anyTag') },
            ...knownTags.map(({ tag: name, accounts }) => ({
              value: name,
              label: `${name} (${accounts})`,
            })),
          ]"
        />
      </div>
      <p v-if="status === 'deleting'" class="text-muted-foreground order-last basis-full">
        {{ t('user.deletingHint') }}
      </p>
      <Button v-if="writable" :as="RouterLink" :to="{ name: 'user-new' }" class="ml-auto">
        <Plus />{{ t('user.create') }}
      </Button>
    </template>
    <template #selection>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="setStatus(selected, 'enable')"
      >
        <CircleCheck />{{ t('user.enable') }}
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="setStatus(selected, 'disable')"
      >
        <Ban />{{ t('user.disable') }}
      </Button>
      <Button v-if="can('notification:send')" variant="outline" size="sm" @click="notify">
        <Megaphone />{{ t('user.notify') }}
      </Button>
      <Button variant="outline" size="sm" @click="tagging.open = true">
        <Tag />{{ t('user.tagSelected') }}
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="batch.isPending.value"
        @click="remove(selected)"
      >
        <Trash2 />{{ t('common.delete') }}
      </Button>
      <FormDialog
        v-model:open="tagging.open"
        :title="t('user.tagTitle', selected.length)"
        :action="t(tagging.action === 'tag' ? 'user.tagAdd' : 'user.tagRemove')"
        :loading="tagSelected.isPending.value"
        @submit="tagSelected.mutate()"
      >
        <Segmented
          v-model="tagging.action"
          :label="t('user.tagSelected')"
          :options="[
            { value: 'tag', label: t('user.tagAdd') },
            { value: 'untag', label: t('user.tagRemove') },
          ]"
        />
        <FormField :label="t('user.tag')">
          <Input
            v-model="tagging.tag"
            required
            maxlength="32"
            list="user-tags"
            autocomplete="off"
          />
          <datalist id="user-tags">
            <option v-for="known in knownTags ?? []" :key="known.tag" :value="known.tag" />
          </datalist>
        </FormField>
      </FormDialog>
    </template>

    <template #cell-user="{ row }">
      <div class="flex items-center gap-3">
        <Avatar :name="row.username" :url="row.avatar_url" />
        <div class="min-w-0">
          <p class="font-medium">
            {{ row.username }}
            <Badge v-if="row.source !== 'local'" variant="muted" class="ml-1">
              {{ row.source.replace(/^oidc:/, '') }}
            </Badge>
          </p>
          <p v-if="row.display_name || row.email" class="text-muted-foreground text-xs">
            {{ [row.display_name, row.email].filter(Boolean).join(' · ') }}
          </p>
          <div v-if="row.tags?.length" class="mt-1 flex flex-wrap gap-1">
            <Badge v-for="name in row.tags" :key="name" variant="muted">{{ name }}</Badge>
          </div>
        </div>
      </div>
    </template>
    <template #cell-role="{ row }">
      <div class="flex flex-wrap gap-1">
        <Badge
          v-for="name in shownRoles(row)"
          :key="name"
          :variant="name === 'user' ? 'muted' : 'soft'"
        >
          {{ roleName(name) }}
        </Badge>
      </div>
    </template>
    <template #cell-status="{ row }">
      <Badge :variant="statusTone(row.status)">{{ statusLabel(row.status) }}</Badge>
    </template>
    <template #cell-login="{ row }">
      <span class="text-muted-foreground whitespace-nowrap">
        {{ row.last_login_at ? relativeTime(row.last_login_at, locale) : t('user.neverLoggedIn') }}
      </span>
    </template>
    <template v-if="writable || can('user:impersonate')" #actions="{ row }">
      <IconButton v-if="actable(row)" :label="t('impersonation.start')" @click="actAs(row)">
        <VenetianMask />
      </IconButton>
      <IconButton
        v-if="writable"
        :as="RouterLink"
        :to="{ name: 'user-edit', params: { id: row.id } }"
        :label="t('common.edit')"
      >
        <Pencil />
      </IconButton>
      <IconButton
        v-if="writable && manageable(row)"
        :label="t('common.delete')"
        @click="remove([row.id])"
        ><Trash2
      /></IconButton>
    </template>
    <template #empty>
      <State :icon="Users" :title="t('user.emptyTitle')">
        <Button v-if="writable" :as="RouterLink" :to="{ name: 'user-new' }">
          <Plus />{{ t('user.create') }}
        </Button>
      </State>
    </template>
  </DataTable>
</template>
