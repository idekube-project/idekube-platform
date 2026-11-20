<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  BookOpen,
  CircleAlert,
  LoaderCircle,
  Play,
  RefreshCw,
  SquareArrowOutUpRight,
} from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import Button from '@/components/ui/Button.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { useWorkspaceActions } from '@/composables/workspaceActions'
import { errorText } from '@/i18n/errors'
import { cores, dateTime, size } from '@/lib/format'
import { useLtiSignIn } from './lti'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const id = String(route.params.id)
const { ready, error: signInError } = useLtiSignIn()

type Activity = Schemas['ActivityOut']

// What the student does next with their workspace for the activity.
function next(a?: Activity) {
  const workspace = a?.workspace
  if (!workspace) return 'create'
  if (workspace.desired === 'stopped') return 'start'
  return workspace.phase === 'running' ? 'open' : 'wait'
}

const activity = useQuery({
  ...apiQuery('/v1/canvas/activities/{id}', () => ({ params: { path: { id } } })),
  enabled: ready,
  // Until the files are taken and the workspace runs.
  refetchInterval: ({ state: { data } }) =>
    data?.state === 'pending' || next(data) === 'wait' ? 3000 : false,
})
const workspace = computed(() => activity.data.value?.workspace)
const step = computed(() => next(activity.data.value))

const create = useAction(
  () => unwrap(api.POST('/v1/canvas/activities/{id}/workspace', { params: { path: { id } } })),
  { invalidate: ['canvas'] },
)
const { start } = useWorkspaceActions()
const resume = () => start.mutate(workspace.value!, { onSuccess: () => activity.refetch() })
const sync = useAction(
  () => unwrap(api.POST('/v1/canvas/activities/{id}/sync', { params: { path: { id } } })),
  { invalidate: ['canvas'], success: () => t('plugins.canvas.syncing') },
)
const open = () => router.push(`/workspaces/${workspace.value!.id}/open`)
</script>

<template>
  <main class="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-5 p-5">
    <State
      v-if="signInError || activity.error.value"
      :icon="CircleAlert"
      tone="danger"
      :title="t('plugins.canvas.openFailed')"
      :body="errorText(signInError ?? activity.error.value)"
    />
    <div
      v-else-if="!activity.data.value"
      class="text-muted-foreground flex items-center justify-center gap-2"
      role="status"
    >
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('common.loading') }}
    </div>
    <article v-else class="border-border bg-card space-y-4 rounded-xl border p-6">
      <header class="flex items-start gap-3">
        <span
          class="bg-primary/10 text-primary flex size-10 shrink-0 items-center justify-center rounded-lg"
        >
          <BookOpen class="size-5" aria-hidden="true" />
        </span>
        <div>
          <p class="text-muted-foreground text-xs">{{ activity.data.value.course }}</p>
          <h1 class="text-lg font-semibold">{{ activity.data.value.title }}</h1>
        </div>
      </header>
      <dl class="text-muted-foreground grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <dt>{{ t('resources.cpu_m') }}</dt>
        <dd class="text-foreground">{{ cores(activity.data.value.cpu_m, locale) }} vCPU</dd>
        <dt>{{ t('resources.memory_mb') }}</dt>
        <dd class="text-foreground">{{ size(activity.data.value.memory_mb, locale) }}</dd>
        <dt>{{ t('plugins.canvas.files') }}</dt>
        <dd class="text-foreground">
          <template v-if="activity.data.value.state === 'pending'">{{
            t('plugins.canvas.taking')
          }}</template>
          <template v-else-if="activity.data.value.state === 'failed'">
            {{ t('plugins.canvas.takingFailed') }}: {{ activity.data.value.status_message }}
          </template>
          <template v-else>
            {{ t('plugins.canvas.filesTaken', { n: activity.data.value.files.length }) }}
            <span v-if="activity.data.value.synced_at" class="text-muted-foreground">
              · {{ dateTime(activity.data.value.synced_at, locale) }}
            </span>
          </template>
        </dd>
      </dl>
      <footer class="flex flex-wrap items-center gap-3">
        <PhaseBadge v-if="workspace" :phase="workspace.phase" />
        <Button
          v-if="step === 'create'"
          class="ml-auto"
          variant="primary"
          :loading="create.isPending.value"
          :disabled="activity.data.value.state === 'pending'"
          @click="create.mutate()"
        >
          <Play />{{ t('plugins.canvas.start') }}
        </Button>
        <Button
          v-else-if="step === 'start'"
          class="ml-auto"
          variant="primary"
          :loading="start.isPending.value"
          @click="resume"
        >
          <Play />{{ t('plugins.canvas.start') }}
        </Button>
        <Button v-else class="ml-auto" variant="primary" :disabled="step === 'wait'" @click="open">
          <SquareArrowOutUpRight />{{ t('plugins.canvas.openWorkspace') }}
        </Button>
        <Button
          v-if="activity.data.value.teaches"
          :loading="sync.isPending.value"
          @click="sync.mutate()"
        >
          <RefreshCw />{{ t('plugins.canvas.sync') }}
        </Button>
      </footer>
      <p class="text-muted-foreground text-xs">{{ t('plugins.canvas.filesWhere') }}</p>
    </article>
  </main>
</template>
