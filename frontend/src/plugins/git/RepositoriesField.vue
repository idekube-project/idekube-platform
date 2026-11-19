<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Lock, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas, unwrap } from '@/api/client'
import FormSection from '@/components/FormSection.vue'
import Button from '@/components/ui/Button.vue'
import IconButton from '@/components/ui/IconButton.vue'
import Input from '@/components/ui/Input.vue'
import SearchInput from '@/components/ui/SearchInput.vue'
import Select from '@/components/ui/Select.vue'

interface Clone {
  url: string
  ref: string
  dir: string
}

type Asked = Schemas['WorkspaceExtensionsAsked']

const props = defineProps<{ extensions: Asked }>()
const emit = defineEmits<{ 'update:extensions': [Asked] }>()
const { t } = useI18n()

const clones = ref<Clone[]>([])
// What the workspace asks of the plugin: only the repositories filled in.
watch(
  clones,
  (list) => {
    const repositories = list
      .filter(({ url }) => url.trim())
      .map(({ url, ref, dir }) => ({
        url: url.trim(),
        ...(ref.trim() && { ref: ref.trim() }),
        ...(dir.trim() && { dir: dir.trim() }),
      }))
    const asked: Asked = { ...props.extensions, git: { repositories } }
    if (!repositories.length) delete asked.git
    emit('update:extensions', asked)
  },
  { deep: true },
)

const { data: accounts } = useQuery({
  queryKey: ['git', 'accounts'],
  queryFn: () => unwrap(api.GET('/v1/git/accounts')),
})
const listable = computed(() => (accounts.value ?? []).filter(({ provider }) => provider))
const account = ref('')
watch(listable, (list) => (account.value ||= list[0]?.id ?? ''), { immediate: true })
const search = ref('')
const { data: found, isFetching } = useQuery({
  queryKey: ['git', 'repositories', account, search],
  queryFn: () =>
    unwrap(
      api.GET('/v1/git/repositories', {
        params: { query: { account: account.value, q: search.value } },
      }),
    ),
  enabled: () => !!account.value,
})
const picked = (url: string) => clones.value.some((c) => c.url === url)
</script>

<template>
  <FormSection :title="t('plugins.git.repositories')" :hint="t('plugins.git.repositoriesHint')">
    <div v-if="listable.length" class="space-y-2">
      <div class="flex flex-wrap gap-2">
        <Select
          v-if="listable.length > 1"
          v-model="account"
          class="w-56"
          :options="listable.map((a) => ({ value: a.id, label: `${a.login} · ${a.host}` }))"
        />
        <SearchInput v-model="search" class="flex-1" :placeholder="t('plugins.git.find')" />
      </div>
      <ul class="border-line max-h-48 overflow-y-auto rounded-md border p-1">
        <li v-for="repo in found" :key="repo.url">
          <button
            type="button"
            class="hover:bg-raised flex h-8 w-full items-center gap-2 rounded px-2 text-left disabled:opacity-50"
            :disabled="picked(repo.url)"
            @click="clones.push({ url: repo.url, ref: repo.ref, dir: '' })"
          >
            <Lock v-if="repo.private" class="text-muted size-3.5" aria-hidden="true" />
            <span class="flex-1 truncate">{{ repo.name }}</span>
            <Plus class="text-muted size-4" aria-hidden="true" />
          </button>
        </li>
        <li v-if="found && !found.length && !isFetching" class="text-muted px-2 py-1.5">
          {{ t('plugins.git.noneFound') }}
        </li>
      </ul>
    </div>
    <ul class="space-y-2">
      <li
        v-for="(clone, index) in clones"
        :key="index"
        class="grid gap-2 sm:grid-cols-[1fr_8rem_10rem_auto]"
      >
        <Input
          v-model="clone.url"
          type="url"
          :placeholder="t('plugins.git.url')"
          :aria-label="t('plugins.git.url')"
        />
        <Input
          v-model="clone.ref"
          :placeholder="t('plugins.git.ref')"
          :aria-label="t('plugins.git.ref')"
        />
        <Input
          v-model="clone.dir"
          :placeholder="t('plugins.git.dir')"
          :aria-label="t('plugins.git.dir')"
        />
        <IconButton :label="t('common.delete')" @click="clones.splice(index, 1)"
          ><Trash2
        /></IconButton>
      </li>
    </ul>
    <Button size="sm" @click="clones.push({ url: '', ref: '', dir: '' })">
      <Plus />{{ t('plugins.git.addByURL') }}
    </Button>
  </FormSection>
</template>
