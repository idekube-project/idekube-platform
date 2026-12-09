<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Eye, EyeOff, GitBranch, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import CheckedInput from '@/components/common/CheckedInput.vue'
import DataTable from '@/components/common/DataTable.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { brandOf, mark } from '@/lib/brands'
import { rules, violation, type Rule } from '@/lib/rules'
import { suggestHostSlug } from './hostSlug'

// A provider as the git settings section holds it; the secret comes masked.
interface Provider {
  name: string
  kind: 'github' | 'gitlab' | 'gitea'
  title: string
  base_url: string
  client_id: string
  client_secret: string
}

const SECRET_MASK = '**********'
const KINDS = ['github', 'gitlab', 'gitea'] as const
// Where the public hosts of a kind are, to start from.
const PUBLIC: Record<string, string> = {
  github: 'https://github.com',
  gitlab: 'https://gitlab.com',
}

const { t } = useI18n()
const { can } = useMe()
const page = ref(1)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) => {
    const value = (name: string) => all.find((s) => s.name === name)?.value
    const git = value('git') as
      { providers?: Provider[]; allow_insecure_http?: boolean } | undefined
    return {
      providers: git?.providers ?? [],
      allowInsecureHTTP: git?.allow_insecure_http ?? false,
      external: (value('platform') as { external_url?: string } | undefined)?.external_url ?? '',
    }
  },
})
const providers = computed(() => data.value?.providers)
const allowInsecureHTTP = computed(() => data.value?.allowInsecureHTTP ?? false)
const callback = computed(
  () => `${(data.value?.external || window.location.origin).replace(/\/+$/, '')}/v1/git/callback`,
)
const columns = computed(() => [
  { key: 'title', label: t('modules.git.hostsTitle') },
  { key: 'kind', label: t('modules.git.kind'), class: 'hidden md:table-cell' },
  { key: 'client', label: t('modules.git.clientID'), class: 'hidden lg:table-cell' },
])

const save = useAction(
  (list: Provider[]) =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'git' } },
        body: { providers: list } as never,
      }),
    ),
  { invalidate: ['settings', 'meta'], success: () => t('modules.git.hostsSaved') },
)

const saveSecurity = useAction(
  (allow: boolean) =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'git' } },
        body: { allow_insecure_http: allow } as never,
      }),
    ),
  { invalidate: ['settings', 'meta'], success: () => t('modules.git.securitySaved') },
)

const blank = (): Provider => ({
  name: '',
  kind: 'github',
  title: '',
  base_url: PUBLIC.github!,
  client_id: '',
  client_secret: '',
})
// The provider being edited, and which one it was: its name stays, since
// the stored secret and the connected accounts are matched by it.
const editing = reactive({ open: false, was: '', provider: blank() })
const secretShown = ref(false)
const secretInputId = useId()
const submitted = ref(false)
function edit(p?: Provider) {
  secretShown.value = false
  submitted.value = false
  Object.assign(editing, { open: true, was: p?.name ?? '', provider: { ...(p ?? blank()) } })
}
function pickKind(kind: string) {
  const p = editing.provider
  if (!p.base_url || Object.values(PUBLIC).includes(p.base_url)) p.base_url = PUBLIC[kind] ?? ''
  p.kind = kind as Provider['kind']
}
const existingNames = computed(() =>
  (providers.value ?? []).filter((o) => o.name !== editing.was).map((o) => o.name),
)
// A name from the host, for a provider that has none yet.
const suggested = computed(() =>
  suggestHostSlug(editing.provider.base_url, editing.provider.kind, existingNames.value),
)
const effectiveName = computed(() =>
  (editing.was || editing.provider.name || suggested.value).trim(),
)
const nameRule = computed<Rule>(() => ({
  ...rules.slug,
  check: (value: string) =>
    existingNames.value.includes(value.trim()) ? t('modules.git.nameDuplicate') : undefined,
}))
const fallbackNameError = computed(() => {
  if (editing.was || editing.provider.name) return undefined
  if (!effectiveName.value) return submitted.value ? t('modules.git.nameRequired') : undefined
  return existingNames.value.includes(effectiveName.value)
    ? t('modules.git.nameDuplicate')
    : undefined
})
function submit() {
  submitted.value = true
  const name = effectiveName.value
  if (!editing.was && (!name || violation(name, nameRule.value))) return
  const p = {
    ...editing.provider,
    name,
    title: editing.provider.title || t(`modules.git.kinds.${editing.provider.kind}`),
  }
  const others = (providers.value ?? []).filter((o) => o.name !== editing.was)
  const list = editing.was
    ? (providers.value ?? []).map((o) => (o.name === editing.was ? p : o))
    : [...others, p]
  save.mutate(list, { onSuccess: () => (editing.open = false) })
}
async function remove(p: Provider) {
  if (
    await confirm({
      title: t('modules.git.removeHostTitle', { title: p.title || p.name }),
      body: t('modules.git.removeHostBody'),
      action: t('common.delete'),
    })
  )
    save.mutate((providers.value ?? []).filter((o) => o.name !== p.name))
}
</script>

<template>
  <div class="space-y-4">
    <section class="border-border bg-card space-y-2 rounded-xl border p-5">
      <h2 class="text-base font-semibold">{{ t('modules.git.callbackTitle') }}</h2>
      <p class="text-muted-foreground">{{ t('modules.git.callbackHint') }}</p>
      <CopyBlock :text="callback" />
      <p
        v-if="data && !data.external"
        class="text-warning flex flex-wrap items-center gap-x-2 text-xs"
      >
        <span>{{ t('modules.git.externalUnset') }}</span>
        <RouterLink
          v-if="can('settings:read')"
          :to="{ name: 'settings', query: { section: 'platform' } }"
          class="underline underline-offset-4"
        >
          {{ t('modules.git.configureExternalURL') }}
        </RouterLink>
      </p>
    </section>

    <section
      class="border-border bg-card flex items-center justify-between gap-4 rounded-xl border p-5"
    >
      <div class="space-y-1">
        <h2 class="text-base font-semibold">
          {{ t('modules.git.settings.fields.git.allow_insecure_http') }}
        </h2>
        <p class="text-muted-foreground text-sm">
          {{ t('modules.git.settings.hints.git.allow_insecure_http') }}
        </p>
      </div>
      <Switch
        :model-value="allowInsecureHTTP"
        :disabled="saveSecurity.isPending.value"
        :aria-label="t('modules.git.settings.fields.git.allow_insecure_http')"
        @update:model-value="(v) => saveSecurity.mutate(!!v)"
      />
    </section>

    <DataTable
      v-model:page="page"
      :columns
      :rows="providers"
      :row-key="(p) => p.name"
      :row-label="(p) => p.title || p.name"
      :total="providers?.length ?? 0"
      :page-size="50"
      :error
      @retry="refetch()"
    >
      <template #toolbar>
        <Button class="ml-auto" @click="edit()"><Plus />{{ t('modules.git.addHost') }}</Button>
      </template>
      <template #cell-title="{ row }">
        <p class="font-medium">{{ row.title || row.name }}</p>
        <p class="text-muted-foreground font-mono text-xs">{{ row.base_url }}</p>
      </template>
      <template #cell-kind="{ row }">
        <span class="inline-flex items-center gap-2">
          <component
            :is="mark(brandOf(row.title, row.kind) ?? row.kind)"
            class="text-muted-foreground size-4"
          />
          {{ t(`modules.git.kinds.${row.kind}`) }}
        </span>
      </template>
      <template #cell-client="{ row }">
        <span class="font-mono text-xs">{{ row.client_id }}</span>
      </template>
      <template #actions="{ row }">
        <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click="remove(row)"><Trash2 /></IconButton>
      </template>
      <template #empty>
        <State
          :icon="GitBranch"
          :title="t('modules.git.noHosts')"
          :body="t('modules.git.noHostsBody')"
        >
          <Button @click="edit()"><Plus />{{ t('modules.git.addHost') }}</Button>
        </State>
      </template>
    </DataTable>
  </div>

  <FormDialog
    v-model:open="editing.open"
    :title="editing.was ? t('modules.git.editHost') : t('modules.git.addHost')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    @submit="submit"
  >
    <FormField :label="t('modules.git.kind')">
      <Segmented
        :model-value="editing.provider.kind"
        :label="t('modules.git.kind')"
        :options="
          KINDS.map((k) => ({ value: k, label: t(`modules.git.kinds.${k}`), icon: mark(k) }))
        "
        @update:model-value="pickKind"
      />
    </FormField>
    <FormField :label="t('modules.git.address')" :hint="t('modules.git.addressHint')">
      <Input v-model="editing.provider.base_url" type="url" required />
    </FormField>
    <FormField :label="t('modules.git.shownAs')">
      <Input
        v-model="editing.provider.title"
        :placeholder="t(`modules.git.kinds.${editing.provider.kind}`)"
        maxlength="64"
      />
    </FormField>
    <FormField
      v-if="!editing.was"
      :label="t('modules.git.name')"
      :hint="t('modules.git.nameHint')"
      :error="fallbackNameError"
    >
      <CheckedInput v-model="editing.provider.name" :placeholder="suggested" :rule="nameRule" />
    </FormField>
    <FormField :label="t('modules.git.clientID')">
      <Input v-model="editing.provider.client_id" required autocomplete="off" />
    </FormField>
    <FormField
      :for="secretInputId"
      :label="t('modules.git.clientSecret')"
      :hint="
        editing.was && editing.provider.client_secret === SECRET_MASK
          ? t('modules.git.secretKeepHint')
          : undefined
      "
    >
      <div class="relative">
        <Input
          :id="secretInputId"
          v-model="editing.provider.client_secret"
          :type="secretShown ? 'text' : 'password'"
          required
          autocomplete="off"
          class="pr-9"
        />
        <IconButton
          class="absolute top-1/2 right-1 -translate-y-1/2"
          :label="secretShown ? t('common.hide') : t('common.show')"
          @click="secretShown = !secretShown"
        >
          <EyeOff v-if="secretShown" /><Eye v-else />
        </IconButton>
      </div>
    </FormField>
    <p class="text-muted-foreground text-xs">
      {{ t(`modules.git.register.${editing.provider.kind}`) }}
    </p>
  </FormDialog>
</template>
