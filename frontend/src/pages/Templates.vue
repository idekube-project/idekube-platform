<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { CircleAlert, LayoutTemplate, Plus } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import TemplateSummary from '@/components/TemplateSummary.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import DataTable from '@/components/ui/DataTable.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import State from '@/components/ui/State.vue'
import Tabs from '@/components/ui/Tabs.vue'
import { useMe } from '@/composables/me'
import { useTeam } from '@/composables/team'
import { useFilter, usePaging, useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'
import { described, STATUS_TONE, type Template } from '@/lib/templates'

type Scope = 'usable' | 'team' | 'review' | 'all'

const { t, locale } = useI18n()
const router = useRouter()
const { can } = useMe()
const { current: team } = useTeam()
const q = useFilter('q')
const { page, pageSize, offset } = usePaging()
const view = useQueryParam('view', { resetsPage: true })

const scopes = computed(() => [
  { value: 'usable', label: t('template.view.usable') },
  { value: 'team', label: t('template.view.team') },
  ...(can('template:review') ? [{ value: 'review', label: t('template.view.review') }] : []),
  ...(can('template:read') ? [{ value: 'all', label: t('template.view.all') }] : []),
])
const scope = computed<Scope>({
  get: () =>
    (scopes.value.some(({ value }) => value === view.value) ? view.value : 'usable') as Scope,
  set: (value) => (view.value = value === 'usable' ? '' : value),
})

const { data, error, refetch } = useQuery({
  queryKey: ['templates', 'list', scope, () => team.value?.id, q, offset],
  queryFn: () =>
    unwrap(
      api.GET('/v1/templates', {
        params: {
          query: {
            scope: scope.value,
            team_id: scope.value === 'team' ? team.value?.id : undefined,
            q: q.value || undefined,
            limit: scope.value === 'usable' ? 100 : pageSize,
            offset: scope.value === 'usable' ? 0 : offset.value,
          },
        },
      }),
    ),
  enabled: () => scope.value !== 'team' || !!team.value,
  placeholderData: keepPreviousData,
})

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  ...(scope.value === 'team' ? [] : [{ key: 'team', label: t('team.label') }]),
  { key: 'status', label: t('template.status.label') },
  { key: 'updated', label: t('template.updated'), class: 'hidden md:table-cell' },
])

function states(template: Template) {
  const out: { label: string; tone: (typeof STATUS_TONE)[keyof typeof STATUS_TONE] }[] = []
  if (template.published)
    out.push({
      label: t('template.status.published', { number: template.published.number }),
      tone: 'brand',
    })
  if (template.open)
    out.push({
      label: t(`template.status.${template.open.status}`),
      tone: STATUS_TONE[template.open.status],
    })
  if (!template.enabled) out.push({ label: t('template.disabled'), tone: 'warn' })
  if (template.visibility === 'public') out.push({ label: t('template.public'), tone: 'info' })
  return out
}

const openTemplate = (template: Template) =>
  router.push({ name: 'template', params: { id: template.id } })
</script>

<template>
  <div class="mb-4 flex flex-wrap items-center gap-3">
    <SearchInput v-model="q" :placeholder="t('template.search')" />
    <Button
      v-if="can('template:author')"
      :as="RouterLink"
      :to="{ name: 'template-new' }"
      variant="primary"
      class="ml-auto"
    >
      <Plus />{{ t('template.create') }}
    </Button>
  </div>

  <Tabs v-model="scope" :tabs="scopes" :label="t('template.views')">
    <template #usable>
      <State
        v-if="error"
        :icon="CircleAlert"
        tone="danger"
        :title="t('table.loadFailed')"
        :body="errorText(error)"
      />
      <State
        v-else-if="data && !data.items.length"
        :icon="LayoutTemplate"
        :title="t(q ? 'table.noMatches' : 'template.emptyTitle')"
        :body="q ? undefined : t('template.emptyBody')"
      />
      <ul v-else class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <li v-for="template in data?.items" :key="template.id">
          <RouterLink
            :to="{ name: 'template', params: { id: template.id } }"
            class="border-line bg-surface hover:border-line-strong flex h-full flex-col gap-3 rounded-xl border p-4 transition-colors"
          >
            <div class="min-w-0">
              <p class="flex items-center gap-2">
                <span class="truncate font-medium">{{ template.name }}</span>
                <Badge v-if="template.visibility === 'team'" class="ml-auto">{{
                  template.team_name
                }}</Badge>
              </p>
              <p v-if="template.published?.spec.description" class="text-muted mt-1 line-clamp-2">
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
    </template>

    <template v-for="name in ['team', 'review', 'all']" :key="name" #[name]>
      <DataTable
        v-model:page="page"
        :columns
        :rows="data?.items"
        :row-key="(template) => template.id"
        :row-label="(template) => template.name"
        :total="data?.total ?? 0"
        :page-size
        :error
        :filtered="!!q"
        clickable
        @open="openTemplate"
        @retry="refetch()"
        @reset="q = ''"
      >
        <template #cell-name="{ row }">
          <p class="font-medium">{{ row.name }}</p>
          <p v-if="described(row)?.spec.description" class="text-muted line-clamp-1">
            {{ described(row)?.spec.description }}
          </p>
        </template>
        <template #cell-team="{ row }">
          <span class="text-muted">{{ row.team_name }}</span>
        </template>
        <template #cell-status="{ row }">
          <span class="flex flex-wrap gap-1">
            <Badge v-for="state in states(row)" :key="state.label" :tone="state.tone">{{
              state.label
            }}</Badge>
          </span>
        </template>
        <template #cell-updated="{ row }">
          <span class="text-muted whitespace-nowrap">{{
            relativeTime((row.open ?? row.published)?.updated_at ?? row.updated_at, locale)
          }}</span>
        </template>
        <template #empty>
          <State
            :icon="LayoutTemplate"
            :title="t(`template.empty.${name}`)"
            :body="name === 'team' ? t('template.empty.teamBody') : undefined"
          />
        </template>
      </DataTable>
    </template>
  </Tabs>
</template>
