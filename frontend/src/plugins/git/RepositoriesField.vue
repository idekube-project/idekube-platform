<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Lock, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormSection from '@/components/FormSection.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import SearchInput from '@/components/common/SearchInput.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { useModules } from '@/composables/modules'
import DirPicker from './DirPicker.vue'
import { CLONE_MODES, isGitHubRepo, type CloneMode, type MountOption } from './mounts'

interface Clone {
  url: string
  ref: string
  dir: string
  mode: CloneMode
  shallow: boolean
}

type Asked = Schemas['WorkspaceExtensionsAsked']['git']

defineProps<{ asked?: Asked; mounts?: MountOption[] }>()
const emit = defineEmits<{ 'update:asked': [Asked | undefined] }>()
const { t } = useI18n()

const clones = ref<Clone[]>([])
// What the workspace asks of the plugin: only the repositories filled in.
watch(
  clones,
  (list) => {
    const repositories = list
      .filter(({ url }) => url.trim())
      .map(({ url, ref, dir, mode, shallow }) => ({
        url: url.trim(),
        ...(ref.trim() && { ref: ref.trim() }),
        ...(dir.trim() && { dir: dir.trim() }),
        ...(mode !== 'rw' && { mode }),
        ...(shallow && { shallow: true }),
      }))
    emit('update:asked', repositories.length ? { repositories } : undefined)
  },
  { deep: true },
)

// Whether any host is offered to connect an account on, and pick from.
const { told } = useModules()
const gitMeta = computed(() =>
  told<{ providers: { name: string; kind: string }[]; allow_insecure_http?: boolean }>('git'),
)
const offered = computed(() => !!gitMeta.value?.providers.length)
const modeOptions = computed(() =>
  CLONE_MODES.map((m) => ({ value: m, label: t(`modules.git.modes.${m}`) })),
)
const { data: accounts } = useQuery({
  ...apiQuery('/v1/git/accounts'),
})
const showGithubRoNotice = (url: string, mode: CloneMode) =>
  mode === 'ro' && isGitHubRepo(url, accounts.value, gitMeta.value?.providers)
const listable = computed(() => (accounts.value ?? []).filter(({ provider }) => provider))
const account = ref('')
watch(listable, (list) => (account.value ||= list[0]?.id ?? ''), { immediate: true })
const search = ref('')
const { data: found, isFetching } = useQuery({
  ...apiQuery('/v1/git/repositories', () => ({
    params: { query: { account: account.value, q: search.value } },
  })),
  enabled: () => !!account.value,
})
const picked = (url: string) => clones.value.some((c) => c.url === url)
</script>

<template>
  <FormSection :title="t('modules.git.repositories')" :hint="t('modules.git.repositoriesHint')">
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
      <ul class="border-border max-h-48 overflow-y-auto rounded-md border p-1">
        <li v-for="repo in found" :key="repo.url">
          <button
            type="button"
            class="hover:bg-accent flex h-8 w-full items-center gap-2 rounded px-2 text-left disabled:opacity-50"
            :disabled="picked(repo.url)"
            @click="
              clones.push({ url: repo.url, ref: repo.ref, dir: '', mode: 'rw', shallow: false })
            "
          >
            <Lock v-if="repo.private" class="text-muted-foreground size-3.5" aria-hidden="true" />
            <span class="flex-1 truncate">{{ repo.name }}</span>
            <Plus class="text-muted-foreground size-4" aria-hidden="true" />
          </button>
        </li>
        <li v-if="found && !found.length && !isFetching" class="text-muted-foreground px-2 py-1.5">
          {{ t('modules.git.noneFound') }}
        </li>
      </ul>
    </div>
    <p v-else-if="accounts && offered" class="text-muted-foreground text-xs">
      <RouterLink to="/profile?tab=git" class="text-primary underline-offset-2 hover:underline">{{
        t('modules.git.connectToPick')
      }}</RouterLink>
    </p>
    <ul class="space-y-2.5">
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
    <Button
      variant="outline"
      size="sm"
      @click="clones.push({ url: '', ref: '', dir: '', mode: 'rw', shallow: false })"
    >
      <Plus />{{ t('modules.git.addByURL') }}
    </Button>
  </FormSection>
</template>
