<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  BookOpen,
  CircleAlert,
  ExternalLink,
  LoaderCircle,
  Play,
  RefreshCw,
  RotateCw,
  SquareArrowOutUpRight,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import PhaseBadge from '@/components/PhaseBadge.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { stopReasonText, useWorkspaceActions } from '@/composables/workspaceActions'
import { errorText, statusText } from '@/i18n/errors'
import { cores, dateTime, size } from '@/lib/format'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const id = String(route.params.id)

type Activity = Schemas['ActivityOut']

const STUCK_PHASES = new Set(['failed', 'lost', 'unreachable'])

// What the student does next with their workspace for the activity.
function next(a?: Activity) {
  const workspace = a?.workspace
  if (!workspace) return 'create'
  if (workspace.phase === 'deleting') return 'wait'
  if (STUCK_PHASES.has(workspace.phase)) return 'failed'
  if (workspace.desired === 'stopped') return 'start'
  return workspace.phase === 'running' ? 'open' : 'wait'
}

const activity = useQuery({
  ...apiQuery('/v1/canvas/activities/{id}', () => ({ params: { path: { id } } })),
  // Until the files are taken and the workspace runs; stops when stuck in failed/lost/unreachable.
  refetchInterval: ({ state: { data } }) =>
    data?.state === 'pending' || next(data) === 'wait' ? 3000 : false,
})
const workspace = computed(() => activity.data.value?.workspace)
const step = computed(() => next(activity.data.value))
const workspaceStatus = computed(() => (workspace.value ? statusText(workspace.value) : ''))
const workspaceStopReason = computed(() =>
  workspace.value?.stop_reason ? stopReasonText(workspace.value.stop_reason) : '',
)
const workspaceTone = computed(() =>
  workspace.value &&
  (workspace.value.phase === 'failed' || (workspace.value.phase as string) === 'lost')
    ? 'danger'
    : 'warn',
)

const chosenTeam = ref('')
watch(
  () => activity.data.value?.teams,
  (teams) => {
    if (!teams?.length) {
      chosenTeam.value = ''
      return
    }
    if (!teams.some((tm) => tm.id === chosenTeam.value)) {
      chosenTeam.value = teams[0]!.id
    }
  },
  { immediate: true },
)

const selectedTeam = computed(() =>
  activity.data.value?.teams.find((tm) => tm.id === chosenTeam.value),
)
const workspaceTeamHint = computed(() => {
  if (!selectedTeam.value) return ''
  if (selectedTeam.value.course && !selectedTeam.value.member)
    return t('modules.canvas.workspaceTeamJoinHint')
  if (selectedTeam.value.course) return t('modules.canvas.workspaceTeamCourseHint')
  return t('modules.canvas.workspaceTeamOwnHint')
})

function teamLabel(tm: Activity['teams'][number]) {
  if (tm.course && !tm.member) return t('modules.canvas.teamCourseJoin', { name: tm.name })
  if (tm.course) return t('modules.canvas.teamCourse', { name: tm.name })
  if (tm.personal) return t('modules.canvas.teamPersonal', { name: tm.name })
  return tm.name
}

const courseTeamDraft = ref('')
watch(
  () => activity.data.value?.course_team_id,
  (bound) => {
    courseTeamDraft.value = bound ?? ''
  },
  { immediate: true },
)

const create = useAction(
  () =>
    unwrap(
      api.POST('/v1/canvas/activities/{id}/workspace', {
        params: { path: { id } },
        body: { team_id: chosenTeam.value || null },
      }),
    ),
  { invalidate: ['canvas', 'workspaces', 'teams'] },
)
const bindTeam = useAction(
  () =>
    unwrap(
      api.PUT('/v1/canvas/activities/{id}/team', {
        params: { path: { id } },
        body: { team_id: courseTeamDraft.value || null },
      }),
    ),
  {
    invalidate: ['canvas', 'teams'],
    success: () => t('modules.canvas.courseTeamSaved'),
  },
)
const { start, restart } = useWorkspaceActions()
const resume = () => start.mutate(workspace.value!, { onSuccess: () => activity.refetch() })
const retryWorkspace = () =>
  restart.mutate(workspace.value!, { onSuccess: () => activity.refetch() })
const sync = useAction(
  () => unwrap(api.POST('/v1/canvas/activities/{id}/sync', { params: { path: { id } } })),
  { invalidate: ['canvas'], success: () => t('modules.canvas.syncing') },
)
const open = () => router.push(`/workspaces/${workspace.value!.id}/open`)
</script>

<template>
  <main class="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-5 p-5">
    <State
      v-if="activity.error.value"
      :icon="CircleAlert"
      tone="danger"
      :title="t('modules.canvas.openFailed')"
      :body="errorText(activity.error.value)"
    >
      <Button variant="outline" @click="activity.refetch()">{{ t('common.retry') }}</Button>
    </State>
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
        <template v-if="workspace">
          <dt>{{ t('modules.canvas.workspaceTeam') }}</dt>
          <dd class="text-foreground">{{ workspace.team_name }}</dd>
        </template>
        <dt>{{ t('resources.cpu_m') }}</dt>
        <dd class="text-foreground">{{ cores(activity.data.value.cpu_m, locale) }} vCPU</dd>
        <dt>{{ t('resources.memory_mb') }}</dt>
        <dd class="text-foreground">{{ size(activity.data.value.memory_mb, locale) }}</dd>
        <dt>{{ t('modules.canvas.files') }}</dt>
        <dd class="text-foreground">
          <template v-if="activity.data.value.state === 'pending'">{{
            t('modules.canvas.taking')
          }}</template>
          <template v-else-if="activity.data.value.state === 'failed'">
            {{ t('modules.canvas.takingFailed')
            }}<template v-if="activity.data.value.status_message"
              >: {{ activity.data.value.status_message }}</template
            >
          </template>
          <template v-else>
            {{ t('modules.canvas.filesTaken', { n: activity.data.value.files.length }) }}
            <span v-if="activity.data.value.synced_at" class="text-muted-foreground">
              · {{ dateTime(activity.data.value.synced_at, locale) }}
            </span>
          </template>
        </dd>
      </dl>
      <div
        v-if="workspace && (step === 'failed' || workspaceStatus || workspaceStopReason)"
        role="alert"
        class="space-y-1 rounded-lg p-3 text-sm break-words"
        :class="
          workspaceTone === 'danger'
            ? 'bg-destructive/10 text-destructive'
            : 'bg-warning/10 text-warning'
        "
      >
        <p v-if="workspaceStopReason">{{ workspaceStopReason }}</p>
        <p v-if="workspaceStatus">{{ workspaceStatus }}</p>
        <p v-else-if="step === 'failed' && !workspaceStopReason">
          {{ t('modules.canvas.workspaceFailed') }}
        </p>
      </div>
      <FormField
        v-if="step === 'create' && activity.data.value.teams.length > 0"
        :label="t('modules.canvas.workspaceTeam')"
        :hint="workspaceTeamHint"
      >
        <OptionSelect
          v-model="chosenTeam"
          :options="activity.data.value.teams.map((tm) => ({ value: tm.id, label: teamLabel(tm) }))"
        />
      </FormField>
      <p
        v-else-if="step === 'create'"
        role="alert"
        class="bg-warning/10 text-warning rounded-lg p-3 text-sm"
      >
        {{ t('modules.canvas.noTeams') }}
      </p>
      <footer class="flex flex-wrap items-center gap-3">
        <PhaseBadge v-if="workspace" :phase="workspace.phase" />
        <template v-if="step === 'create'">
          <Button
            class="ml-auto"
            :loading="create.isPending.value"
            :disabled="activity.data.value.state === 'pending' || !chosenTeam"
            @click="create.mutate()"
          >
            <Play />{{ t('modules.canvas.start') }}
          </Button>
        </template>
        <template v-else-if="step === 'start'">
          <Button class="ml-auto" :loading="start.isPending.value" @click="resume">
            <Play />{{ t('modules.canvas.start') }}
          </Button>
        </template>
        <template v-else-if="step === 'failed' && workspace">
          <div class="ml-auto flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              :as="RouterLink"
              :to="{ path: '/', query: { ws: workspace.id } }"
            >
              <ExternalLink />{{ t('modules.canvas.workspaceDetails') }}
            </Button>
            <Button
              v-if="workspace.desired === 'stopped'"
              :loading="start.isPending.value"
              @click="resume"
            >
              <Play />{{ t('modules.canvas.start') }}
            </Button>
            <Button v-else :loading="restart.isPending.value" @click="retryWorkspace">
              <RotateCw />{{ t('common.retry') }}
            </Button>
          </div>
        </template>
        <Button v-else class="ml-auto" :disabled="step === 'wait'" @click="open">
          <SquareArrowOutUpRight />{{ t('modules.canvas.openWorkspace') }}
        </Button>
        <Button
          v-if="activity.data.value.teaches"
          variant="outline"
          :loading="sync.isPending.value"
          @click="sync.mutate()"
        >
          <RefreshCw />{{ t('modules.canvas.sync') }}
        </Button>
      </footer>
      <p class="text-muted-foreground text-xs">{{ t('modules.canvas.filesWhere') }}</p>
      <section v-if="activity.data.value.teaches" class="border-border space-y-3 border-t pt-4">
        <FormField
          :label="t('modules.canvas.courseTeam')"
          :hint="t('modules.canvas.courseTeamHint')"
        >
          <div class="flex gap-2">
            <OptionSelect
              v-model="courseTeamDraft"
              :options="[
                { value: '', label: t('modules.canvas.noCourseTeam') },
                ...activity.data.value.manageable_teams.map((tm) => ({
                  value: tm.id,
                  label: tm.name,
                })),
              ]"
            />
            <Button
              variant="outline"
              :loading="bindTeam.isPending.value"
              :disabled="courseTeamDraft === (activity.data.value.course_team_id ?? '')"
              @click="bindTeam.mutate()"
            >
              {{ t('common.save') }}
            </Button>
          </div>
        </FormField>
      </section>
    </article>
  </main>
</template>
