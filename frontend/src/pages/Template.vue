<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  ArrowLeft,
  Check,
  CircleAlert,
  Ellipsis,
  ArrowRightLeft,
  Eye,
  EyeOff,
  Globe,
  Lock,
  Pencil,
  Plus,
  RefreshCw,
  Send,
  Trash2,
  TriangleAlert,
  Undo2,
  X,
} from 'lucide-vue-next'
import { computed, defineAsyncComponent, reactive, ref, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import TemplateSummary from '@/components/TemplateSummary.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'
import FormField from '@/components/common/FormField.vue'
import { Textarea } from '@/components/ui/textarea'
import FormDialog from '@/components/common/FormDialog.vue'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import IconButton from '@/components/common/IconButton.vue'
import ActionMenu, { type MenuItem } from '@/components/common/ActionMenu.vue'
import State from '@/components/common/State.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useTeamSearch } from '@/composables/team'
import { errorText } from '@/i18n/errors'
import { dateTime, relativeTime } from '@/lib/format'
import { STATUS_TONE, rootTasksOf, type Revision } from '@/lib/templates'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const id = route.params.id as string
const path = { template_id: id }

const { data: template, error } = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({ params: { path } })),
})
const { data: history } = useQuery({
  ...apiQuery('/v1/templates/{template_id}/revisions', () => ({ params: { path } })),
  retry: false,
})

const open = computed(() => template.value?.open)
const openRootTasks = computed(() => rootTasksOf(open.value?.spec))
const published = computed(() => template.value?.published)
const writable = computed(() => !!template.value?.writable)
const reviewer = computed(() => can('template:review'))
const openTab = ref('changes')
// The latest revision when a reviewer turned it down and nothing replaced it yet.
const rejection = computed(() => {
  const latest = history.value?.[0]
  return latest?.status === 'rejected' ? latest : undefined
})

const invalidate: Resource[] = ['templates', 'workspaces']
const byNumber = (number: number) => ({ params: { path: { ...path, number } } })
const submit = useAction(
  (number: number) =>
    unwrap(api.POST('/v1/templates/{template_id}/revisions/{number}/submit', byNumber(number))),
  { invalidate, success: () => t('template.submitted') },
)
const withdraw = useAction(
  (number: number) =>
    unwrap(api.POST('/v1/templates/{template_id}/revisions/{number}/withdraw', byNumber(number))),
  { invalidate, success: () => t('template.withdrawn') },
)
const discard = useAction(
  () => unwrap(api.DELETE('/v1/templates/{template_id}/draft', { params: { path } })),
  { invalidate, success: () => t('template.discarded') },
)
async function confirmDiscard() {
  const confirmed = await confirm({
    title: t('template.discardTitle'),
    body: t('template.discardBody'),
    action: t('template.discard'),
  })
  if (confirmed) discard.mutate()
}

const review = reactive({ open: false, approve: true, note: '' })
const decide = useAction(
  () => {
    const number = open.value!.number
    const body = { note: review.note }
    return review.approve
      ? unwrap(
          api.POST('/v1/templates/{template_id}/revisions/{number}/approve', {
            ...byNumber(number),
            body,
          }),
        )
      : unwrap(
          api.POST('/v1/templates/{template_id}/revisions/{number}/reject', {
            ...byNumber(number),
            body,
          }),
        )
  },
  {
    invalidate,
    success: () => t(review.approve ? 'template.approved' : 'template.rejected'),
    done: () => (review.open = false),
  },
)
const startReview = (approve: boolean) => Object.assign(review, { open: true, approve, note: '' })

const update = useAction(
  (body: { visibility?: 'team' | 'public'; enabled?: boolean }) =>
    unwrap(api.PATCH('/v1/templates/{template_id}', { params: { path }, body })),
  { invalidate, success: () => t('template.saved', { name: template.value?.name ?? '' }) },
)
const remove = useAction(
  () => unwrap(api.DELETE('/v1/templates/{template_id}', { params: { path } })),
  {
    invalidate: ['templates'],
    success: () => t('template.deleted', { name: template.value?.name ?? '' }),
    done: () => router.push({ name: 'templates' }),
  },
)

// Those who manage templates and teams give a template to another team,
// or to none: the platform's own.
const movable = computed(() => can('template:manage') && can('team:manage'))
const moving = reactive({ open: false, to: '' })
const GLOBAL = '-'
const moveTeams = useTeamSearch({ all: true, enabled: () => moving.open })
const moveTeamOptions = computed<TeamPickerItem[]>(() =>
  moveTeams.items.value.map((team) => ({
    id: team.id,
    name: team.name,
    personal: team.personal,
    label: team.personal ? t('team.personalOf', { name: team.name }) : team.name,
  })),
)
const seenMoveTeams = shallowReactive(new Map<string, TeamPickerItem>())
watch(
  moveTeamOptions,
  (list) => {
    for (const item of list) seenMoveTeams.set(item.id, item)
  },
  { immediate: true },
)
const moveSelectedTeam = computed<TeamPickerItem | undefined>(() => {
  if (moving.to === GLOBAL)
    return { id: GLOBAL, name: t('template.global'), global: true, label: t('template.global') }
  const seen = seenMoveTeams.get(moving.to)
  if (seen) return seen
  if (template.value?.team_id && moving.to === template.value.team_id) {
    return {
      id: template.value.team_id,
      name: template.value.team_name,
      label: template.value.team_name,
    }
  }
  return undefined
})
const move = useAction(
  () =>
    unwrap(
      api.POST('/v1/templates/{template_id}/move', {
        params: { path },
        body: { team_id: moving.to === GLOBAL ? null : moving.to },
      }),
    ),
  {
    invalidate,
    success: () => t('template.moved', { name: template.value?.name ?? '' }),
    done: () => (moving.open = false),
  },
)

const menu = computed<MenuItem[]>(() => {
  const tpl = template.value
  if (!tpl) return []
  const items: MenuItem[] = []
  if (tpl.team_id && tpl.visibility === 'team' && reviewer.value)
    items.push({
      label: t('template.share'),
      icon: Globe,
      select: () => update.mutate({ visibility: 'public' }),
    })
  if (tpl.team_id && tpl.visibility === 'public' && writable.value)
    items.push({
      label: t('template.unshare'),
      icon: Lock,
      select: () => update.mutate({ visibility: 'team' }),
    })
  if (writable.value) {
    items.push({
      label: t(tpl.enabled ? 'template.disable' : 'template.enable'),
      icon: tpl.enabled ? EyeOff : Eye,
      select: () => update.mutate({ enabled: !tpl.enabled }),
    })
    if (published.value && tpl.enabled) {
      items.push({
        label: t('template.require'),
        icon: RefreshCw,
        select: () => confirmRequire(false),
      })
      items.push({
        label: t('template.requireRestart'),
        icon: RefreshCw,
        select: () => confirmRequire(true),
      })
    }
    if (movable.value)
      items.push({
        label: t('template.move'),
        icon: ArrowRightLeft,
        select: () => Object.assign(moving, { open: true, to: tpl.team_id ?? GLOBAL }),
      })
    items.push({ label: t('template.delete'), icon: Trash2, danger: true, select: confirmRemove })
  }
  return items
})

// The workspaces made from it, as many as the reader may see, which keep
// their own copy when it goes.
const { data: made } = useQuery({
  ...apiQuery('/v1/workspaces', () => ({
    params: {
      query: {
        template_id: path.template_id,
        all: can('workspace:read') || can('workspace:maintain') || can('workspace:manage'),
        limit: 1,
      },
    },
  })),
  enabled: writable,
})
async function confirmRemove() {
  const confirmed = await confirm({
    title: t('template.deleteTitle', { name: template.value!.name }),
    body: made.value?.total
      ? `${t('template.deleteBody')} ${t('template.deleteUsed', { count: made.value.total })}`
      : t('template.deleteBody'),
    action: t('template.delete'),
  })
  if (confirmed) remove.mutate()
}

const require = useAction(
  (restart: boolean) =>
    unwrap(
      api.POST('/v1/templates/{template_id}/require', { params: { path }, body: { restart } }),
    ),
  {
    invalidate: ['workspaces'],
    success: () => t('template.required', { revision: published.value?.number ?? '' }),
  },
)
async function confirmRequire(restart: boolean) {
  const confirmed = await confirm({
    title: t('template.requireTitle', { revision: published.value?.number ?? '' }),
    body: t(restart ? 'template.requireRestartBody' : 'template.requireBody'),
    action: t(restart ? 'template.requireRestart' : 'template.require'),
  })
  if (confirmed) require.mutate(restart)
}

const CodeDiff = defineAsyncComponent(() => import('@/components/code/CodeDiff.vue'))
const CodeEditor = defineAsyncComponent(() => import('@/components/code/CodeEditor.vue'))

const viewing = ref<Revision>()
const who = (name?: string | null) => name ?? t('template.someone')
</script>

<template>
  <div>
    <RouterLink
      :to="{ name: 'templates' }"
      class="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5"
    >
      <ArrowLeft class="size-4" aria-hidden="true" />{{ t('nav.templates') }}
    </RouterLink>
  </div>

  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  />
  <div v-else-if="template" class="max-w-4xl space-y-6">
    <header class="flex flex-wrap items-start gap-3">
      <div class="min-w-0 flex-1">
        <h2 class="truncate text-xl font-semibold">{{ template.name }}</h2>
        <p class="mt-1 flex flex-wrap items-center gap-1.5">
          <Badge variant="muted">{{
            template.team_id ? template.team_name : t('template.global')
          }}</Badge>
          <Badge :variant="template.visibility === 'public' ? 'info' : 'muted'">{{
            t(template.visibility === 'public' ? 'template.public' : 'template.teamOnly')
          }}</Badge>
          <Badge v-if="!template.enabled" variant="warning">{{ t('template.disabled') }}</Badge>
        </p>
      </div>
      <Button
        v-if="published && template.enabled"
        :as="RouterLink"
        :to="{ name: 'workspace-new', query: { template: template.id } }"
      >
        <Plus />{{ t('template.use') }}
      </Button>
      <Button
        v-if="writable && can('template:author') && open?.status !== 'pending'"
        variant="outline"
        :as="RouterLink"
        :to="{ name: 'template-edit', params: { id: template.id } }"
      >
        <Pencil />{{ t('common.edit') }}
      </Button>
      <ActionMenu v-if="menu.length" :items="menu" align="end">
        <IconButton :label="t('common.more')"><Ellipsis /></IconButton>
      </ActionMenu>
    </header>

    <p
      v-if="rejection"
      class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-lg p-3"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>
        {{
          t('template.rejectedNote', {
            number: rejection.number,
            name: who(rejection.reviewer_name),
          })
        }}
        <span class="block font-medium">{{ rejection.review_note }}</span>
      </span>
    </p>

    <section v-if="open" class="border-border bg-card space-y-4 rounded-xl border p-5">
      <div class="flex flex-wrap items-center gap-2">
        <h3 class="font-semibold">{{ t('template.revision', { number: open.number }) }}</h3>
        <Badge :variant="STATUS_TONE[open.status]">{{ t(`template.status.${open.status}`) }}</Badge>
        <span class="text-muted-foreground text-xs">
          {{
            open.submitted_at
              ? t('template.submittedBy', {
                  name: who(open.author_name),
                  when: relativeTime(open.submitted_at, locale),
                })
              : t('template.editedBy', {
                  name: who(open.author_name),
                  when: relativeTime(open.updated_at, locale),
                })
          }}
        </span>
        <span class="flex-1" />
        <template v-if="open.status === 'draft' && writable">
          <Button
            v-if="published"
            variant="outline"
            size="sm"
            :loading="discard.isPending.value"
            @click="confirmDiscard"
          >
            <Undo2 />{{ t('template.discard') }}
          </Button>
          <Button size="sm" :loading="submit.isPending.value" @click="submit.mutate(open.number)">
            <Send />{{ t('template.submit') }}
          </Button>
        </template>
        <template v-if="open.status === 'pending'">
          <Button
            v-if="writable"
            variant="outline"
            size="sm"
            :loading="withdraw.isPending.value"
            @click="withdraw.mutate(open.number)"
          >
            <Undo2 />{{ t('template.withdraw') }}
          </Button>
          <template v-if="reviewer">
            <Button variant="outline" size="sm" @click="startReview(false)"
              ><X />{{ t('template.reject') }}</Button
            >
            <Button size="sm" @click="startReview(true)">
              <Check />{{ t('template.approve') }}
            </Button>
          </template>
        </template>
      </div>
      <p v-if="open.status === 'pending' && reviewer" class="text-muted-foreground text-xs">
        {{ t('template.reviewHint') }}
      </p>
      <div
        v-if="openRootTasks.length"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3 text-sm"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-1">
          <p class="font-medium">
            {{
              t('template.rootTasksWarning.bannerTitle', {
                count: openRootTasks.length,
                names: openRootTasks.join(', '),
              })
            }}
          </p>
          <p class="text-xs opacity-90">
            {{ t('template.rootTasksWarning.bannerBody') }}
          </p>
        </div>
      </div>
      <TabPanels
        v-model="openTab"
        :label="t('template.revision', { number: open.number })"
        :tabs="[
          { value: 'changes', label: t('template.changes') },
          { value: 'preview', label: t('template.preview') },
        ]"
      >
        <template #changes>
          <CodeDiff
            v-if="published"
            :original="published.source"
            :modified="open.source"
            :label="t('template.changes')"
          />
          <CodeEditor v-else :model-value="open.source" :label="t('template.document')" readonly />
        </template>
        <template #preview>
          <p class="mb-2 font-medium">{{ open.spec.name }}</p>
          <p v-if="open.spec.description" class="text-muted-foreground mb-3">
            {{ open.spec.description }}
          </p>
          <TemplateSummary :spec="open.spec" />
        </template>
      </TabPanels>
    </section>

    <section v-if="published" class="border-border bg-card space-y-4 rounded-xl border p-5">
      <div class="flex flex-wrap items-center gap-2">
        <h3 class="font-semibold">{{ t('template.publishedTitle') }}</h3>
        <Badge variant="soft">{{ t('template.revision', { number: published.number }) }}</Badge>
        <span v-if="published.reviewed_at" class="text-muted-foreground text-xs">
          {{
            t('template.approvedBy', {
              name: who(published.reviewer_name),
              when: dateTime(published.reviewed_at, locale),
            })
          }}
        </span>
        <span class="flex-1" />
        <Button variant="outline" size="sm" @click="viewing = published">{{
          t('template.viewDocument')
        }}</Button>
      </div>
      <p v-if="published.spec.description" class="text-muted-foreground">
        {{ published.spec.description }}
      </p>
      <TemplateSummary :spec="published.spec" />
      <p v-if="published.review_note" class="bg-muted rounded-lg p-3">
        {{ published.review_note }}
      </p>
    </section>
    <p v-else class="text-muted-foreground">{{ t('template.notPublished') }}</p>

    <section v-if="history?.length" class="space-y-2.5">
      <h3 class="font-semibold">{{ t('template.history') }}</h3>
      <ul class="border-border divide-border bg-card divide-y rounded-xl border">
        <li v-for="revision in history" :key="revision.number">
          <button
            type="button"
            class="hover:bg-accent flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 text-left"
            @click="viewing = revision"
          >
            <span class="w-10 font-medium tabular-nums">#{{ revision.number }}</span>
            <Badge :variant="STATUS_TONE[revision.status]">{{
              t(`template.status.${revision.status}`)
            }}</Badge>
            <span class="text-muted-foreground min-w-0 flex-1 truncate">
              {{ who(revision.author_name) }}
              <template v-if="revision.reviewer_name">
                · {{ t('template.reviewedBy', { name: revision.reviewer_name }) }}</template
              >
              <template v-if="revision.review_note">
                · {{ t('template.quoted', { note: revision.review_note }) }}</template
              >
            </span>
            <span class="text-muted-foreground text-xs whitespace-nowrap">{{
              relativeTime(revision.updated_at, locale)
            }}</span>
          </button>
        </li>
      </ul>
    </section>
  </div>
  <div v-else class="bg-muted h-64 max-w-4xl animate-pulse rounded-xl" aria-busy="true" />

  <FormDialog
    v-model:open="moving.open"
    :title="t('template.moveTitle', { name: template?.name ?? '' })"
    :description="t('template.moveHint')"
    :action="t('template.move')"
    :loading="move.isPending.value"
    @submit="move.mutate()"
  >
    <FormField :label="t('team.label')">
      <TeamPicker
        :teams="moveTeamOptions"
        :pinned="[
          { id: GLOBAL, name: t('template.global'), global: true, label: t('template.global') },
        ]"
        :selected-id="moving.to"
        :selected-item="moveSelectedTeam"
        :aria-label="t('team.label')"
        server-search
        :loading="moveTeams.loading.value"
        :has-more="moveTeams.hasMore.value"
        :error="moveTeams.error.value"
        @select="(id) => (moving.to = id)"
        @search="(q) => (moveTeams.search.value = q)"
        @load-more="moveTeams.loadMore"
        @retry="moveTeams.refetch()"
      />
    </FormField>
  </FormDialog>
  <FormDialog
    v-model:open="review.open"
    :title="t(review.approve ? 'template.approveTitle' : 'template.rejectTitle')"
    :description="t(review.approve ? 'template.approveBody' : 'template.rejectBody')"
    :action="t(review.approve ? 'template.approve' : 'template.reject')"
    :loading="decide.isPending.value"
    @submit="decide.mutate()"
  >
    <div
      v-if="review.approve && openRootTasks.length"
      role="alert"
      class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3 text-sm"
    >
      <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <p>
        {{
          t('template.rootTasksWarning.approveConfirm', {
            names: openRootTasks.join(', '),
          })
        }}
      </p>
    </div>
    <FormField :label="t('template.note')" :hint="review.approve ? t('form.optional') : undefined">
      <Textarea v-model="review.note" rows="4" maxlength="4000" :required="!review.approve" />
    </FormField>
  </FormDialog>

  <Modal
    :open="!!viewing"
    side="right"
    :title="viewing ? t('template.revision', { number: viewing.number }) : ''"
    @update:open="(shown) => shown || (viewing = undefined)"
  >
    <CodeEditor
      v-if="viewing"
      :model-value="viewing.source"
      :label="t('template.document')"
      readonly
    />
  </Modal>
</template>
