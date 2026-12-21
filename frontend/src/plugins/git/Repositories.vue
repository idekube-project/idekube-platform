<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  ArrowDown,
  Check,
  CircleAlert,
  GitBranch,
  LoaderCircle,
  Lock,
  Pencil,
  Plus,
  Trash2,
  X,
} from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import { tasksQuery } from '@/api/sidecar'
import CopyBlock from '@/components/CopyBlock.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useModules } from '@/composables/modules'
import { errorText } from '@/i18n/errors'
import DirPicker from './DirPicker.vue'
import {
  CLONE_MODES,
  displayCloneDir,
  isGitHubRepo,
  joinCloneDir,
  splitCloneDir,
  stepNameForClone,
  writableMounts,
  type CloneMode,
  type MountOption,
} from './mounts'

const MAX_REPOSITORIES = 8

const props = defineProps<{
  workspace: Schemas['WorkspaceOut']
  mounts?: MountOption[]
  card?: boolean
}>()
const { t } = useI18n()
const { can } = useMe()

const repositories = computed(() => props.workspace.extensions.git?.repositories ?? [])
const locked = computed(() => !!props.workspace.managed)

// Fetch active workspace volume mounts only when the parent slot did not pass them.
const { data: fetchedVolumes } = useQuery({
  ...apiQuery('/v1/volumes', () => ({
    params: {
      query: {
        workspace_id: props.workspace.id,
        all: can('storage:read') || can('storage:manage'),
        limit: 100,
      },
    },
  })),
  select: (page) => page.items,
  enabled: () => props.mounts === undefined && !!props.workspace.id,
})

const mountOptions = computed<MountOption[]>(() => {
  if (props.mounts !== undefined) return writableMounts(props.mounts)
  return writableMounts(
    (fetchedVolumes.value ?? []).flatMap((v) =>
      v.auto_delete
        ? []
        : v.mounts
            .filter((m) => m.workspace_id === props.workspace.id && !m.read_only)
            .map((m) => ({ path: m.mount_path, name: v.name, readOnly: m.read_only })),
    ),
  )
})

// How each clone went, as the workspace's tasks tell while it runs: the step
// of a repository is named after where it goes.
const running = computed(
  () =>
    props.workspace.phase === 'running' && !!props.workspace.url && repositories.value.length > 0,
)
const tasks = useQuery({
  ...tasksQuery(() => props.workspace.id),
  enabled: running,
  retry: 1,
  refetchInterval: (query) =>
    query.state.data?.some((task) => task.state === 'pending' || task.state === 'running')
      ? 2000
      : false,
})
const taskOf = (repo: { url: string; dir?: string }) =>
  tasks.data.value?.find((task) => task.name === stepNameForClone(repo))
const stateOf = (repo: { url: string; dir?: string }) => taskOf(repo)?.state
const shown = {
  pending: { tone: 'muted', label: 'modules.git.cloning' },
  running: { tone: 'info', label: 'modules.git.cloning' },
  succeeded: { tone: 'soft', label: 'modules.git.cloned' },
  failed: { tone: 'danger', label: 'modules.git.cloneFailed' },
} as const

type RepoMode =
  | { kind: 'idle' }
  | { kind: 'adding' }
  | { kind: 'editing'; key: string }
  | { kind: 'removing'; key: string }

const repoKey = (repo: { url: string; dir?: string }) => `${repo.url}\0${repo.dir ?? ''}`
const mode = ref<RepoMode>({ kind: 'idle' })
const manual = reactive({ url: '', ref: '', dir: '', mode: 'rw' as CloneMode, shallow: false })
const editDraft = reactive({ url: '', ref: '', dir: '', mode: 'rw' as CloneMode, shallow: false })

function toggleAdding() {
  mode.value = mode.value.kind === 'adding' ? { kind: 'idle' } : { kind: 'adding' }
}

watch(repositories, (list) => {
  const current = mode.value
  if (current.kind === 'editing' && !list.some((r) => repoKey(r) === current.key)) {
    mode.value = { kind: 'idle' }
  }
})

const { told } = useModules()
const gitMeta = computed(() =>
  told<{ providers: { name: string; kind: string }[]; allow_insecure_http?: boolean }>('git'),
)
const offered = computed(() => !!gitMeta.value?.providers.length)
const modeOptions = computed(() =>
  CLONE_MODES.map((m) => ({ value: m, label: t(`modules.git.modes.${m}`) })),
)
const {
  data: accounts,
  error: accountsError,
  refetch: refetchAccounts,
} = useQuery({
  ...apiQuery('/v1/git/accounts'),
  enabled: () => mode.value.kind === 'adding' || mode.value.kind === 'editing',
})
const showGithubRoNotice = (url: string, cloneMode: CloneMode) =>
  cloneMode === 'ro' && isGitHubRepo(url, accounts.value, gitMeta.value?.providers)
const listable = computed(() => (accounts.value ?? []).filter(({ provider }) => provider))
const account = ref('')
watch(listable, (list) => (account.value ||= list[0]?.id ?? ''), { immediate: true })
const search = ref('')
const {
  data: found,
  error: foundError,
  isFetching,
  refetch: refetchFound,
} = useQuery({
  ...apiQuery('/v1/git/repositories', () => ({
    params: { query: { account: account.value, q: search.value } },
  })),
  enabled: () => mode.value.kind === 'adding' && !!account.value,
})
const picked = (url: string) => repositories.value.some((c) => c.url === url)

const save = useAction(
  ({ next }: { next: Schemas['Clone'][]; action: 'add' | 'edit' | 'remove' }) =>
    unwrap(
      api.PUT('/v1/workspaces/{workspace_id}/git/repositories', {
        params: { path: { workspace_id: props.workspace.id } },
        body: { repositories: next },
      }),
    ),
  {
    invalidate: ['workspaces', 'sidecar'],
    success: ({ action }) =>
      t(
        action === 'add'
          ? 'modules.git.repositoryAdded'
          : action === 'edit'
            ? 'modules.git.repositoryUpdated'
            : 'modules.git.repositoryRemoved',
      ),
    done: () => {
      if (mode.value.kind === 'removing') mode.value = { kind: 'idle' }
    },
    onError: () => {
      if (mode.value.kind === 'removing') mode.value = { kind: 'idle' }
    },
  },
)

function pickFromProvider(repo: Schemas['Repository']) {
  manual.url = repo.url
  manual.ref = repo.ref
  if (manual.dir) {
    const { mount } = splitCloneDir(manual.dir, mountOptions.value)
    manual.dir = joinCloneDir(mount, '', repo.url)
  }
}

function addClone(clone: {
  url: string
  ref?: string
  dir?: string
  mode?: CloneMode
  shallow?: boolean
}) {
  if (repositories.value.length >= MAX_REPOSITORIES) return
  const cleaned: Schemas['Clone'] = {
    url: clone.url.trim(),
    ...(clone.ref?.trim() && { ref: clone.ref.trim() }),
    ...(clone.dir?.trim() && { dir: clone.dir.trim() }),
    ...(clone.mode && clone.mode !== 'rw' && { mode: clone.mode }),
    ...(clone.shallow && { shallow: true }),
  }
  if (!cleaned.url) return
  const next = [...repositories.value, cleaned]
  save.mutate(
    { next, action: 'add' },
    {
      onSuccess: () => {
        Object.assign(manual, { url: '', ref: '', dir: '', mode: 'rw', shallow: false })
        if (next.length >= MAX_REPOSITORIES && mode.value.kind === 'adding') {
          mode.value = { kind: 'idle' }
        }
      },
    },
  )
}

function startEdit(repo: Schemas['Clone']) {
  mode.value = { kind: 'editing', key: repoKey(repo) }
  Object.assign(editDraft, {
    url: repo.url,
    ref: repo.ref ?? '',
    dir: repo.dir ?? '',
    mode: (repo.mode ?? 'rw') as CloneMode,
    shallow: !!repo.shallow,
  })
}

function saveEdit(targetKey: string) {
  const index = repositories.value.findIndex((r) => repoKey(r) === targetKey)
  if (index === -1) {
    mode.value = { kind: 'idle' }
    return
  }
  const cleaned: Schemas['Clone'] = {
    url: editDraft.url.trim(),
    ...(editDraft.ref.trim() && { ref: editDraft.ref.trim() }),
    ...(editDraft.dir.trim() && { dir: editDraft.dir.trim() }),
    ...(editDraft.mode !== 'rw' && { mode: editDraft.mode }),
    ...(editDraft.shallow && { shallow: true }),
  }
  if (!cleaned.url) return
  const next = repositories.value.map((repo, i) => (i === index ? cleaned : repo))
  save.mutate(
    { next, action: 'edit' },
    {
      onSuccess: () => {
        if (mode.value.kind === 'editing' && mode.value.key === targetKey) {
          mode.value = { kind: 'idle' }
        }
      },
    },
  )
}

async function removeClone(repo: Schemas['Clone']) {
  const key = repoKey(repo)
  if (
    !(await confirm({
      title: t('modules.git.removeRepositoryTitle', { repo: repo.url }),
      body: t('modules.git.removeKeepsFiles'),
      action: t('common.remove'),
    }))
  )
    return
  const index = repositories.value.findIndex((r) => repoKey(r) === key)
  if (index === -1) return
  mode.value = { kind: 'removing', key }
  save.mutate({
    next: repositories.value.filter((_, i) => i !== index),
    action: 'remove',
  })
}
</script>

<template>
  <section :class="['space-y-2.5', card && 'border-border bg-card rounded-xl border p-5']">
    <header class="flex items-center justify-between gap-2">
      <h3 class="font-semibold">{{ t('modules.git.repositories') }}</h3>
      <Button
        v-if="!locked && repositories.length < MAX_REPOSITORIES"
        type="button"
        variant="outline"
        size="sm"
        @click="toggleAdding"
      >
        <X v-if="mode.kind === 'adding'" /><Plus v-else />
        {{ t(mode.kind === 'adding' ? 'common.close' : 'modules.git.addRepository') }}
      </Button>
    </header>

    <ul v-if="repositories.length" class="space-y-1.5">
      <li v-for="repo in repositories" :key="repoKey(repo)" class="space-y-2">
        <form
          v-if="mode.kind === 'editing' && mode.key === repoKey(repo) && !locked"
          class="border-border space-y-2 rounded-lg border p-2.5"
          @submit.prevent="saveEdit(repoKey(repo))"
        >
          <div class="grid gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
            <Input
              v-model="editDraft.url"
              type="url"
              required
              :placeholder="t('modules.git.url')"
              :aria-label="t('modules.git.url')"
            />
            <Input
              v-model="editDraft.ref"
              :placeholder="t('modules.git.ref')"
              :aria-label="t('modules.git.ref')"
            />
          </div>
          <DirPicker v-model="editDraft.dir" :mounts="mountOptions" :repo-url="editDraft.url" />
          <div class="flex flex-wrap items-center gap-3">
            <OptionSelect
              v-model="editDraft.mode"
              class="w-44"
              :aria-label="t('modules.git.modeLabel')"
              :options="modeOptions"
            />
            <label class="inline-flex cursor-pointer items-center gap-2 text-xs">
              <Checkbox v-model="editDraft.shallow" />
              <span>{{ t('modules.git.shallow') }}</span>
            </label>
          </div>
          <p v-if="showGithubRoNotice(editDraft.url, editDraft.mode)" class="text-warning text-xs">
            {{ t('modules.git.githubRoNotice') }}
          </p>
          <div class="flex items-center justify-end gap-2">
            <Button type="button" variant="ghost" size="sm" @click="mode = { kind: 'idle' }">
              <X />{{ t('common.cancel') }}
            </Button>
            <Button type="submit" size="sm" :loading="save.isPending.value">
              <Check />{{ t('common.save') }}
            </Button>
          </div>
        </form>
        <template v-else>
          <div class="flex flex-wrap items-center gap-2">
            <GitBranch class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
            <span class="min-w-0 flex-1 truncate font-mono text-xs">{{ repo.url }}</span>
            <span v-if="repo.ref" class="text-muted-foreground text-xs">{{ repo.ref }}</span>
            <span class="text-muted-foreground font-mono text-xs"
              >→ {{ displayCloneDir(repo) }}</span
            >
            <Badge v-if="repo.mode && repo.mode !== 'rw'" variant="muted">
              {{ t(`modules.git.modes.${repo.mode}`) }}
            </Badge>
            <Badge v-if="repo.shallow" variant="muted">{{ t('modules.git.shallow') }}</Badge>
            <Badge v-if="stateOf(repo)" :variant="shown[stateOf(repo)!].tone">
              {{ t(shown[stateOf(repo)!].label)
              }}<template v-if="stateOf(repo) === 'failed' && taskOf(repo)?.exit_code">
                · {{ taskOf(repo)!.exit_code }}</template
              >
            </Badge>
            <IconButton
              v-if="!locked"
              :label="t('common.edit')"
              :disabled="save.isPending.value"
              @click="startEdit(repo)"
            >
              <Pencil />
            </IconButton>
            <IconButton
              v-if="!locked"
              :label="t('common.delete')"
              :loading="
                mode.kind === 'removing' && mode.key === repoKey(repo) && save.isPending.value
              "
              :disabled="save.isPending.value"
              @click="removeClone(repo)"
            >
              <Trash2 />
            </IconButton>
          </div>
          <details
            v-if="taskOf(repo)?.state === 'failed'"
            class="border-destructive/30 bg-destructive/5 rounded-lg border text-xs open:pb-2"
          >
            <summary
              class="text-destructive flex cursor-pointer items-center justify-between gap-2 px-3 py-1.5 font-medium"
            >
              <span>{{ t('modules.git.cloneFailureDetails') }}</span>
              <RouterLink
                v-if="card"
                :to="{ path: '/', query: { ws: workspace.id } }"
                class="text-primary font-normal underline-offset-2 hover:underline"
                @click.stop
              >
                {{ t('modules.git.viewTasks') }}
              </RouterLink>
            </summary>
            <CopyBlock
              v-if="taskOf(repo)?.log"
              :text="taskOf(repo)!.log"
              max-height="max-h-48"
              class="mx-3"
            />
            <p v-else class="text-muted-foreground px-3">{{ t('tasks.noOutput') }}</p>
          </details>
        </template>
      </li>
    </ul>
    <p v-else class="text-muted-foreground text-sm">{{ t('modules.git.noRepositories') }}</p>

    <div
      v-if="mode.kind === 'adding' && !locked"
      class="border-border space-y-3 rounded-lg border p-3"
    >
      <div
        v-if="accountsError && !accounts"
        role="alert"
        class="border-destructive/30 bg-destructive/10 text-destructive flex flex-wrap items-center gap-2 rounded-md border p-2.5 text-xs"
      >
        <CircleAlert class="size-3.5 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1">{{ errorText(accountsError) }}</span>
        <Button variant="outline" size="sm" @click="refetchAccounts()">
          {{ t('common.retry') }}
        </Button>
      </div>
      <div v-else-if="listable.length" class="space-y-2">
        <div class="flex flex-wrap gap-2">
          <OptionSelect
            v-if="listable.length > 1"
            v-model="account"
            class="w-56"
            :aria-label="t('modules.git.accountLabel')"
            :options="listable.map((a) => ({ value: a.id, label: `${a.login} · ${a.host}` }))"
          />
          <SearchInput v-model="search" class="flex-1" :placeholder="t('modules.git.find')" />
        </div>
        <div
          v-if="foundError"
          role="alert"
          class="border-destructive/30 bg-destructive/10 space-y-2 rounded-md border p-2.5 text-xs"
        >
          <p class="text-destructive flex items-start gap-1.5">
            <CircleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            <span>{{ errorText(foundError) }}</span>
          </p>
          <div class="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" @click="refetchFound()">
              {{ t('common.retry') }}
            </Button>
            <RouterLink
              to="/profile?tab=git"
              class="text-primary underline-offset-2 hover:underline"
            >
              {{ t('modules.git.manageAccounts') }}
            </RouterLink>
          </div>
        </div>
        <div
          v-else-if="isFetching && !found?.length"
          class="border-border text-muted-foreground flex items-center gap-2 rounded-md border px-3 py-3 text-xs"
          role="status"
        >
          <LoaderCircle class="size-3.5 animate-spin" aria-hidden="true" />
          {{ t('common.loading') }}
        </div>
        <ul
          v-else
          class="border-border max-h-40 overflow-y-auto rounded-md border p-1"
          :class="isFetching && 'opacity-60'"
        >
          <li v-for="repo in found" :key="repo.url">
            <button
              type="button"
              class="hover:bg-accent flex h-8 w-full items-center gap-2 rounded px-2 text-left disabled:opacity-50"
              :class="manual.url === repo.url && !picked(repo.url) && 'bg-accent'"
              :aria-pressed="manual.url === repo.url"
              :disabled="picked(repo.url) || save.isPending.value"
              @click="pickFromProvider(repo)"
            >
              <Lock v-if="repo.private" class="text-muted-foreground size-3.5" aria-hidden="true" />
              <span class="flex-1 truncate">{{ repo.name }}</span>
              <span
                v-if="picked(repo.url)"
                class="text-muted-foreground inline-flex items-center gap-1 text-xs"
              >
                <Check class="size-3.5" aria-hidden="true" />
                {{ t('modules.git.alreadyAdded') }}
              </span>
              <span
                v-else-if="manual.url === repo.url"
                class="text-primary inline-flex items-center gap-1 text-xs"
              >
                <Check class="size-3.5" aria-hidden="true" />
                {{ t('modules.git.selectedToFill') }}
              </span>
              <span v-else class="text-muted-foreground inline-flex items-center gap-1 text-xs">
                <ArrowDown class="size-3.5" aria-hidden="true" />
                {{ t('modules.git.useInForm') }}
              </span>
            </button>
          </li>
          <li v-if="found && !found.length" class="text-muted-foreground px-2 py-1.5">
            {{ t('modules.git.noneFound') }}
          </li>
        </ul>
      </div>
      <p v-else-if="accounts" class="text-muted-foreground text-xs">
        <RouterLink to="/profile?tab=git" class="text-primary underline-offset-2 hover:underline">{{
          t(offered ? 'modules.git.connectToPick' : 'modules.git.addTokenToClone')
        }}</RouterLink>
      </p>
      <form class="space-y-2" @submit.prevent="addClone(manual)">
        <div class="grid gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
          <Input
            v-model="manual.url"
            type="url"
            required
            :placeholder="t('modules.git.url')"
            :aria-label="t('modules.git.url')"
          />
          <Input
            v-model="manual.ref"
            :placeholder="t('modules.git.ref')"
            :aria-label="t('modules.git.ref')"
          />
        </div>
        <DirPicker v-model="manual.dir" :mounts="mountOptions" :repo-url="manual.url" />
        <div class="flex flex-wrap items-center gap-3">
          <OptionSelect
            v-model="manual.mode"
            class="w-44"
            :aria-label="t('modules.git.modeLabel')"
            :options="modeOptions"
          />
          <label class="inline-flex cursor-pointer items-center gap-2 text-xs">
            <Checkbox v-model="manual.shallow" />
            <span>{{ t('modules.git.shallow') }}</span>
          </label>
        </div>
        <p v-if="showGithubRoNotice(manual.url, manual.mode)" class="text-warning text-xs">
          {{ t('modules.git.githubRoNotice') }}
        </p>
        <div class="flex justify-end">
          <Button
            type="submit"
            variant="outline"
            size="sm"
            :disabled="repositories.length >= MAX_REPOSITORIES"
            :loading="save.isPending.value"
          >
            <Plus />{{ t('modules.git.add') }}
          </Button>
        </div>
      </form>
    </div>

    <p class="text-muted-foreground text-xs">
      {{ t('modules.git.liveCloneHint') }} {{ t('modules.git.removeKeepsFiles') }}
    </p>
  </section>
</template>
