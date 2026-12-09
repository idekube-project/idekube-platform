<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Check, CircleAlert, LoaderCircle, Lock, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormSection from '@/components/FormSection.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { useModules } from '@/composables/modules'
import { errorText } from '@/i18n/errors'
import DirPicker from './DirPicker.vue'
import { CLONE_MODES, isGitHubRepo, type CloneMode, type MountOption } from './mounts'

const MAX_REPOSITORIES = 8

interface Clone {
  url: string
  ref: string
  dir: string
  mode: CloneMode
  shallow: boolean
}

type Asked = Schemas['WorkspaceExtensionsAsked']['git']

const props = defineProps<{ asked?: Asked; mounts?: MountOption[] }>()
const emit = defineEmits<{ 'update:asked': [Asked | undefined] }>()
const { t } = useI18n()

function fromAsked(asked?: Asked): Clone[] {
  return (asked?.repositories ?? []).slice(0, MAX_REPOSITORIES).map((r) => ({
    url: r.url ?? '',
    ref: r.ref ?? '',
    dir: r.dir ?? '',
    mode: (r.mode ?? 'rw') as CloneMode,
    shallow: !!r.shallow,
  }))
}

function toAsked(list: Clone[]): Asked | undefined {
  const repositories = list
    .filter(({ url }) => url.trim())
    .slice(0, MAX_REPOSITORIES)
    .map(({ url, ref, dir, mode, shallow }) => ({
      url: url.trim(),
      ...(ref.trim() && { ref: ref.trim() }),
      ...(dir.trim() && { dir: dir.trim() }),
      ...(mode !== 'rw' && { mode }),
      ...(shallow && { shallow: true }),
    }))
  return repositories.length ? { repositories } : undefined
}

const clones = ref<Clone[]>(fromAsked(props.asked))
watch(
  () => props.asked,
  (next) => {
    if (JSON.stringify(next ?? null) !== JSON.stringify(toAsked(clones.value) ?? null)) {
      clones.value = fromAsked(next)
    }
  },
)
// What the workspace asks of the plugin: only the repositories filled in.
watch(
  clones,
  (list) => {
    emit('update:asked', toAsked(list))
  },
  { deep: true },
)

const atLimit = computed(() => clones.value.length >= MAX_REPOSITORIES)

// Whether any host is offered to connect an account on, and pick from.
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
})
const showGithubRoNotice = (url: string, mode: CloneMode) =>
  mode === 'ro' && isGitHubRepo(url, accounts.value, gitMeta.value?.providers)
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
  enabled: () => !!account.value,
})
const picked = (url: string) => clones.value.some((c) => c.url === url)

function addFromProvider(repo: Schemas['Repository']) {
  if (atLimit.value || picked(repo.url)) return
  clones.value.push({ url: repo.url, ref: repo.ref, dir: '', mode: 'rw', shallow: false })
}
function addBlank() {
  if (atLimit.value) return
  clones.value.push({ url: '', ref: '', dir: '', mode: 'rw', shallow: false })
}
</script>

<template>
  <FormSection :title="t('modules.git.repositories')" :hint="t('modules.git.repositoriesHint')">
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
          <RouterLink to="/profile?tab=git" class="text-primary underline-offset-2 hover:underline">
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
        class="border-border max-h-48 overflow-y-auto rounded-md border p-1"
        :class="isFetching && 'opacity-60'"
      >
        <li v-for="repo in found" :key="repo.url">
          <button
            type="button"
            class="hover:bg-accent flex h-8 w-full items-center gap-2 rounded px-2 text-left disabled:opacity-50"
            :disabled="picked(repo.url) || atLimit"
            @click="addFromProvider(repo)"
          >
            <Lock v-if="repo.private" class="text-muted-foreground size-3.5" aria-hidden="true" />
            <span class="flex-1 truncate">{{ repo.name }}</span>
            <Check
              v-if="picked(repo.url)"
              class="text-muted-foreground size-4"
              aria-hidden="true"
            />
            <Plus v-else class="text-muted-foreground size-4" aria-hidden="true" />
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
    <ul v-if="clones.length" class="space-y-2.5">
      <li v-for="(clone, index) in clones" :key="index" class="space-y-2 rounded-md border p-2.5">
        <div class="grid gap-2 sm:grid-cols-[1fr_8rem_auto]">
          <Input
            v-model="clone.url"
            type="url"
            :placeholder="t('modules.git.url')"
            :aria-label="t('modules.git.url')"
          />
          <Input
            v-model="clone.ref"
            :placeholder="t('modules.git.ref')"
            :aria-label="t('modules.git.ref')"
          />
          <IconButton :label="t('common.delete')" @click="clones.splice(index, 1)"
            ><Trash2
          /></IconButton>
        </div>
        <DirPicker v-model="clone.dir" :mounts="mounts" :repo-url="clone.url" />
        <div class="flex flex-wrap items-center gap-3">
          <OptionSelect
            v-model="clone.mode"
            class="w-44"
            :aria-label="t('modules.git.modeLabel')"
            :options="modeOptions"
          />
          <label class="inline-flex cursor-pointer items-center gap-2 text-xs">
            <Checkbox v-model="clone.shallow" />
            <span>{{ t('modules.git.shallow') }}</span>
          </label>
        </div>
        <p v-if="showGithubRoNotice(clone.url, clone.mode)" class="text-warning text-xs">
          {{ t('modules.git.githubRoNotice') }}
        </p>
      </li>
    </ul>
    <div class="flex flex-wrap items-center gap-3">
      <Button variant="outline" size="sm" :disabled="atLimit" @click="addBlank">
        <Plus />{{ t('modules.git.addByURL') }}
      </Button>
      <p v-if="atLimit" class="text-muted-foreground text-xs">
        {{ t('modules.git.repositoryLimit', { max: MAX_REPOSITORIES }) }}
      </p>
    </div>
  </FormSection>
</template>
