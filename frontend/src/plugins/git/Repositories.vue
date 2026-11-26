<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { GitBranch, Lock, Plus, Trash2, X } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import { tasksQuery } from '@/api/sidecar'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useModules } from '@/composables/modules'

const props = defineProps<{ workspace: Schemas['WorkspaceOut']; card?: boolean }>()
const { t } = useI18n()

const repositories = computed(() => props.workspace.extensions.git?.repositories ?? [])
const locked = computed(() => !!props.workspace.managed)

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
const dirOf = (repo: { url: string; dir?: string }) =>
  repo.dir || (repo.url.replace(/\/+$/, '').split('/').pop() ?? '').replace(/\.git$/, '')
const stateOf = (repo: { url: string; dir?: string }) =>
  tasks.data.value?.find((task) => task.name === `git-${dirOf(repo).replaceAll('/', '-')}`)?.state
const shown = {
  pending: { tone: 'muted', label: 'modules.git.cloning' },
  running: { tone: 'info', label: 'modules.git.cloning' },
  succeeded: { tone: 'soft', label: 'modules.git.cloned' },
  failed: { tone: 'danger', label: 'modules.git.cloneFailed' },
} as const

const adding = ref(false)
const manual = reactive({ url: '', ref: '', dir: '' })

const { told } = useModules()
const offered = computed(() => !!told<{ providers: unknown[] }>('git')?.providers.length)
const { data: accounts } = useQuery({
  ...apiQuery('/v1/git/accounts'),
  enabled: adding,
})
const listable = computed(() => (accounts.value ?? []).filter(({ provider }) => provider))
const account = ref('')
watch(listable, (list) => (account.value ||= list[0]?.id ?? ''), { immediate: true })
const search = ref('')
const { data: found, isFetching } = useQuery({
  ...apiQuery('/v1/git/repositories', () => ({
    params: { query: { account: account.value, q: search.value } },
  })),
  enabled: () => adding.value && !!account.value,
})
const picked = (url: string) => repositories.value.some((c) => c.url === url)

const save = useAction(
  ({ next }: { next: Schemas['Clone'][]; action: 'add' | 'remove' }) =>
    unwrap(
      api.PUT('/v1/workspaces/{workspace_id}/git/repositories', {
        params: { path: { workspace_id: props.workspace.id } },
        body: { repositories: next },
      }),
    ),
  {
    invalidate: ['workspaces', 'sidecar'],
    success: ({ action }) =>
      t(action === 'add' ? 'modules.git.repositoryAdded' : 'modules.git.repositoryRemoved'),
  },
)

function addClone(clone: Schemas['Clone']) {
  const cleaned: Schemas['Clone'] = {
    url: clone.url.trim(),
    ...(clone.ref?.trim() && { ref: clone.ref.trim() }),
    ...(clone.dir?.trim() && { dir: clone.dir.trim() }),
  }
  if (!cleaned.url) return
  save.mutate(
    { next: [...repositories.value, cleaned], action: 'add' },
    {
      onSuccess: () => {
        Object.assign(manual, { url: '', ref: '', dir: '' })
      },
    },
  )
}

function removeClone(index: number) {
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
        v-if="!locked && repositories.length < 8"
        type="button"
        variant="outline"
        size="sm"
        @click="adding = !adding"
      >
        <X v-if="adding" /><Plus v-else />
        {{ t(adding ? 'common.close' : 'modules.git.addRepository') }}
      </Button>
    </header>

    <ul v-if="repositories.length" class="space-y-1.5">
      <li
        v-for="(repo, index) in repositories"
        :key="`${repo.url}:${repo.dir ?? ''}:${index}`"
        class="flex items-center gap-2"
      >
        <GitBranch class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate font-mono text-xs">{{ repo.url }}</span>
        <span v-if="repo.ref" class="text-muted-foreground text-xs">{{ repo.ref }}</span>
        <span class="text-muted-foreground text-xs">→ ~/{{ dirOf(repo) }}</span>
        <Badge v-if="stateOf(repo)" :variant="shown[stateOf(repo)!].tone">
          {{ t(shown[stateOf(repo)!].label) }}
        </Badge>
        <IconButton
          v-if="!locked"
          :label="t('common.delete')"
          :disabled="save.isPending.value"
          @click="removeClone(index)"
        >
          <Trash2 />
        </IconButton>
      </li>
    </ul>
    <p v-else class="text-muted-foreground text-sm">{{ t('modules.git.noRepositories') }}</p>

    <div v-if="adding && !locked" class="border-border space-y-3 rounded-lg border p-3">
      <div v-if="listable.length" class="space-y-2">
        <div class="flex flex-wrap gap-2">
          <OptionSelect
            v-if="listable.length > 1"
            v-model="account"
            class="w-56"
            :options="listable.map((a) => ({ value: a.id, label: `${a.login} · ${a.host}` }))"
          />
          <SearchInput v-model="search" class="flex-1" :placeholder="t('modules.git.find')" />
        </div>
        <ul class="border-border max-h-40 overflow-y-auto rounded-md border p-1">
          <li v-for="repo in found" :key="repo.url">
            <button
              type="button"
              class="hover:bg-accent flex h-8 w-full items-center gap-2 rounded px-2 text-left disabled:opacity-50"
              :disabled="picked(repo.url) || save.isPending.value"
              @click="addClone({ url: repo.url, ref: repo.ref })"
            >
              <Lock v-if="repo.private" class="text-muted-foreground size-3.5" aria-hidden="true" />
              <span class="flex-1 truncate">{{ repo.name }}</span>
              <Plus class="text-muted-foreground size-4" aria-hidden="true" />
            </button>
          </li>
          <li
            v-if="found && !found.length && !isFetching"
            class="text-muted-foreground px-2 py-1.5"
          >
            {{ t('modules.git.noneFound') }}
          </li>
        </ul>
      </div>
      <p v-else-if="accounts && offered" class="text-muted-foreground text-xs">
        <RouterLink to="/profile?tab=git" class="text-primary underline-offset-2 hover:underline">{{
          t('modules.git.connectToPick')
        }}</RouterLink>
      </p>
      <form class="grid gap-2 sm:grid-cols-[1fr_7rem_8rem_auto]" @submit.prevent="addClone(manual)">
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
        <Input
          v-model="manual.dir"
          :placeholder="t('modules.git.dir')"
          :aria-label="t('modules.git.dir')"
        />
        <Button type="submit" variant="outline" :loading="save.isPending.value">
          <Plus />{{ t('modules.git.add') }}
        </Button>
      </form>
    </div>

    <p class="text-muted-foreground text-xs">
      {{ t('modules.git.liveCloneHint') }} {{ t('modules.git.removeKeepsFiles') }}
    </p>
  </section>
</template>
