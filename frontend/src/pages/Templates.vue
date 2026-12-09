<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { CircleAlert, Eye, EyeOff, LayoutTemplate, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import TemplateSummary from '@/components/TemplateSummary.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import State from '@/components/common/State.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import { reportBatch, useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useTeam } from '@/composables/team'
import { useFilter, usePaging, useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'
import { described, STATUS_TONE, type Template } from '@/lib/templates'

type Scope = 'usable' | 'team' | 'global' | 'review' | 'all'

const { t, locale } = useI18n()
const router = useRouter()
const { can } = useMe()
const { current: team, everyone } = useTeam()
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()
const view = useQueryParam('view', { resetsPage: true })

const scopes = computed(() => [
  { value: 'usable', label: t('template.view.usable') },
  { value: 'team', label: t('template.view.team') },
  ...(can('template:review') ? [{ value: 'review', label: t('template.view.review') }] : []),
  ...(can('template:read')
    ? [
        { value: 'global', label: t('template.view.global') },
        { value: 'all', label: t('template.view.all') },
      ]
    : []),
])
// Under All teams, those who see every template start from all of them.
const fallback = computed(() => (everyone.value && can('template:read') ? 'all' : 'usable'))
const scope = computed<Scope>({
  get: () =>
    (scopes.value.some(({ value }) => value === view.value) ? view.value : fallback.value) as Scope,
  set: (value) => (view.value = value === fallback.value ? '' : value),
})

const usableLimit = ref(100)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/templates', () => ({
    params: {
      query: {
        scope: scope.value,
        team_id: scope.value === 'team' ? team.value?.id : undefined,
        q: q.value || undefined,
        limit: scope.value === 'usable' ? usableLimit.value : pageSize,
        offset: scope.value === 'usable' ? 0 : offset.value,
      },
    },
  })),
  enabled: () => scope.value !== 'team' || !!team.value,
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  ...(scope.value === 'team' || scope.value === 'global'
    ? []
    : [{ key: 'team', label: t('team.label') }]),
  { key: 'status', label: t('template.status.label') },
  { key: 'updated', label: t('template.updated'), class: 'hidden md:table-cell' },
])

function states(template: Template) {
  const out: { label: string; tone: (typeof STATUS_TONE)[keyof typeof STATUS_TONE] }[] = []
  if (template.published)
    out.push({
      label: t('template.status.published', { number: template.published.number }),
      tone: 'soft',
    })
  if (template.open)
    out.push({
      label: t(`template.status.${template.open.status}`),
      tone: STATUS_TONE[template.open.status],
    })
  if (!template.enabled) out.push({ label: t('template.disabled'), tone: 'warning' })
  if (template.visibility === 'public') out.push({ label: t('template.public'), tone: 'info' })
  return out
}

const openTemplate = (template: Template) =>
  router.push({ name: 'template', params: { id: template.id } })

// Many at once, each as alone; those it could not do stay selected.
const selected = ref<string[]>([])
watch([scope, () => team.value?.id, everyone], ([nextScope, nextTeam, nextAll], prev) => {
  selected.value = []
  if (prev && (prev[1] || prev[2]) && (nextTeam !== prev[1] || nextAll !== prev[2])) {
    page.value = 1
    usableLimit.value = 100
  } else if (prev && nextScope !== prev[0]) {
    usableLimit.value = 100
  }
})
const nameOf = (id: string) => data.value?.items.find((template) => template.id === id)?.name ?? id
const batch = useAction(
  async (action: Schemas['TemplateBatch']['action']) => {
    const result = await unwrap(
      api.POST('/v1/templates/batch', { body: { ids: selected.value, action } }),
    )
    reportBatch(result, `template.${action}`, nameOf)
    selected.value = Object.keys(result.failed)
  },
  { invalidate: ['templates'] },
)
async function batchDelete() {
  const confirmed = await confirm({
    title: t('template.deleteManyTitle', selected.value.length),
    body: `${selected.value.map(nameOf).join(', ')}\n\n${t('template.deleteBody')}`,
    action: t('common.delete'),
  })
  if (confirmed) batch.mutate('delete')
}
</script>

<template>
  <div class="mb-4 flex flex-wrap items-center gap-3">
    <SearchInput v-model="q" :placeholder="t('template.search')" />
    <Button
      v-if="can('template:author')"
      :as="RouterLink"
      :to="{ name: 'template-new' }"
      class="ml-auto"
    >
      <Plus />{{ t('template.create') }}
    </Button>
  </div>

  <TabPanels v-model="scope" :tabs="scopes" :label="t('template.views')">
    <template #usable>
      <State
        v-if="error"
        :icon="CircleAlert"
        tone="danger"
        :title="t('table.loadFailed')"
        :body="errorText(error)"
      >
        <Button variant="outline" @click="refetch()">{{ t('common.retry') }}</Button>
      </State>
      <State
        v-else-if="data && !data.items.length"
        :icon="LayoutTemplate"
        :title="t(q ? 'table.noMatches' : 'template.emptyTitle')"
        :body="q ? t('table.noMatchesHint') : t('template.emptyBody')"
      >
        <Button v-if="q" variant="outline" @click="q = ''">{{ t('table.clearFilters') }}</Button>
        <Button v-else-if="can('template:author')" :as="RouterLink" :to="{ name: 'template-new' }">
          <Plus />{{ t('template.create') }}
        </Button>
      </State>
      <div v-else class="space-y-4">
        <ul class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          <li v-for="template in data?.items" :key="template.id">
            <RouterLink
              :to="{ name: 'template', params: { id: template.id } }"
              class="border-border bg-card hover:border-input flex h-full flex-col gap-3 rounded-xl border p-4 transition-colors"
            >
              <div class="min-w-0">
                <p class="flex items-center gap-2">
                  <span class="truncate font-medium">{{ template.name }}</span>
                  <Badge v-if="template.visibility === 'team'" variant="muted" class="ml-auto">{{
                    template.team_name
                  }}</Badge>
                </p>
                <p
                  v-if="template.published?.spec.description"
                  class="text-muted-foreground mt-1 line-clamp-2"
                >
                  {{ template.published.spec.description }}
                </p>
              </div>
              <TemplateSummary
                v-if="template.published"
                :spec="template.published.spec"
                class="mt-auto"
              />
            </RouterLink>
          </li>
        </ul>
        <div v-if="data && data.total > data.items.length" class="flex justify-center">
          <Button variant="outline" size="sm" @click="usableLimit += 100">
            {{ t('common.loadMore') }}
          </Button>
        </div>
      </div>
    </template>

    <template v-for="name in ['team', 'review', 'global', 'all']" :key="name" #[name]>
      <DataTable
        v-model:page="page"
        v-model:selected="selected"
        :columns
        :rows="data?.items"
        :row-key="(template) => template.id"
        :row-label="(template) => template.name"
        :total="data?.total ?? 0"
        :page-size
        :error
        :filtered="!!q"
        :selectable="name !== 'review'"
        :can-select="(template) => template.writable"
        clickable
        @open="openTemplate"
        @retry="refetch()"
        @reset="q = ''"
      >
        <template #selection>
          <Button
            variant="outline"
            size="sm"
            :disabled="batch.isPending.value"
            @click="batch.mutate('enable')"
          >
            <Eye />{{ t('template.enable') }}
          </Button>
          <Button
            variant="outline"
            size="sm"
            :disabled="batch.isPending.value"
            @click="batch.mutate('disable')"
          >
            <EyeOff />{{ t('template.disable') }}
          </Button>
          <Button
            variant="outline"
            size="sm"
            :disabled="batch.isPending.value"
            @click="batchDelete"
          >
            <Trash2 />{{ t('common.delete') }}
          </Button>
        </template>
        <template #cell-name="{ row }">
          <p class="font-medium">{{ row.name }}</p>
          <p v-if="described(row)?.spec.description" class="text-muted-foreground line-clamp-1">
            {{ described(row)?.spec.description }}
          </p>
        </template>
        <template #cell-team="{ row }">
          <span class="text-muted-foreground">{{
            row.team_id ? row.team_name : t('template.global')
          }}</span>
        </template>
        <template #cell-status="{ row }">
          <span class="flex flex-wrap gap-1">
            <Badge v-for="state in states(row)" :key="state.label" :variant="state.tone">{{
              state.label
            }}</Badge>
          </span>
        </template>
        <template #cell-updated="{ row }">
          <span class="text-muted-foreground whitespace-nowrap">{{
            relativeTime((row.open ?? row.published)?.updated_at ?? row.updated_at, locale)
          }}</span>
        </template>
        <template #empty>
          <State
            :icon="LayoutTemplate"
            :title="t(`template.empty.${name}`)"
            :body="name === 'team' ? t('template.empty.teamBody') : undefined"
          >
            <Button
              v-if="
                name !== 'review' &&
                can('template:author') &&
                (name !== 'global' || can('template:manage'))
              "
              :as="RouterLink"
              :to="{ name: 'template-new' }"
            >
              <Plus />{{ t('template.create') }}
            </Button>
          </State>
        </template>
      </DataTable>
    </template>
  </TabPanels>
</template>
