<script setup lang="ts">
import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { CircleAlert, GitBranch, KeyRound, Link2, Plus, Trash2, Unlink } from 'lucide-vue-next'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, queriesOf } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useModules } from '@/composables/modules'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { brandOf, mark } from '@/lib/brands'
import { dateTime } from '@/lib/format'

type Account = Schemas['AccountOut']
// What the plugin tells about the providers people may connect through.
interface Provider {
  name: string
  title: string
  kind: string
  supports_read_only?: boolean
}

// A host's mark, by what it is called, else by its kind.
const markOf = (p: { title: string; kind: string }) => {
  const brand = brandOf(p.title, p.kind)
  return brand ? mark(brand) : GitBranch
}
const { t, te, tm, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()
const { told } = useModules()
const gitMeta = () => told<{ providers: Provider[]; allow_insecure_http?: boolean }>('git')
const providers = () => gitMeta()?.providers ?? []
const allowInsecureHTTP = computed(() => !!gitMeta()?.allow_insecure_http)

const {
  data: accounts,
  error,
  isPending,
  refetch,
} = useQuery({
  ...apiQuery('/v1/git/accounts'),
})

function gitErrorText(code: string): string {
  if (/^[a-z0-9_]+$/.test(code)) {
    const key = `errors.${code}`
    if (te(key) && typeof tm(key) === 'string') return t(key)
  }
  return t('modules.git.connectionFailed')
}

// Back from a provider: say how connecting went, and clear the callback query once.
onMounted(() => {
  const didConnect = typeof route.query.connected === 'string' ? route.query.connected : ''
  const didFail = typeof route.query.git_error === 'string' ? route.query.git_error : ''
  if (!didConnect && !didFail) return
  if (didConnect) toast.success(t('modules.git.connected', { provider: titleOf(didConnect) }))
  if (didFail) toast.error(gitErrorText(didFail))
  const query = { ...route.query }
  delete query.connected
  delete query.git_error
  void router.replace({ query })
})
const titleOf = (name: string) => providers().find((p) => p.name === name)?.title ?? name
const through = (name: string) => accounts.value?.find((a) => a.provider === name)
// Tokens, and accounts of providers no longer offered.
const tokens = computed(() =>
  (accounts.value ?? []).filter((a) => !providers().some((p) => p.name === a.provider)),
)

const scopeChoices = reactive<Record<string, 'rw' | 'ro'>>({})
const scopeOf = (name: string) => scopeChoices[name] ?? 'rw'
const scopeOptions = computed(() => [
  { value: 'rw', label: t('modules.git.scopes.rw') },
  { value: 'ro', label: t('modules.git.scopes.ro') },
])

const connect = useAction(
  ({ name, scope }: { name: string; scope: 'rw' | 'ro' }) =>
    unwrap(
      api.POST('/v1/git/providers/{name}/connect', {
        params: { path: { name }, query: scope === 'ro' ? { scope: 'ro' } : undefined },
      }),
    ),
  { invalidate: [] },
)
const go = (name: string) =>
  connect.mutate(
    { name, scope: scopeOf(name) },
    { onSuccess: ({ url }) => window.location.assign(url) },
  )

const adding = ref(false)
const host = ref('')
const username = ref('')
const secret = ref('')
const tokenScope = ref<'rw' | 'ro'>('rw')
function startAdding() {
  host.value = username.value = secret.value = ''
  tokenScope.value = 'rw'
  adding.value = true
}
const add = useAction(
  () =>
    unwrap(
      api.POST('/v1/git/accounts', {
        body: {
          url: host.value,
          username: username.value,
          token: secret.value,
          scope: tokenScope.value,
        },
      }),
    ),
  {
    invalidate: ['git'],
    success: () => t('modules.git.tokenAdded'),
    done: () => (adding.value = false),
  },
)

const queryClient = useQueryClient()
const remove = useMutation({
  mutationFn: ({ account, force }: { account: Account; force?: boolean }) =>
    unwrap(
      api.DELETE('/v1/git/accounts/{account_id}', {
        params: { path: { account_id: account.id }, query: force ? { force: true } : undefined },
      }),
    ),
  onSuccess: async (res, { account }) => {
    await queryClient.invalidateQueries(queriesOf('git'))
    if (res.upstream_revoked) {
      toast.success(t('modules.git.removedRevoked', { host: account.host }))
      return
    }
    switch (res.upstream_note) {
      case 'gitea_no_revoke':
        toast.success(t('modules.git.removedManualRevokeGitea', { host: account.host }))
        break
      case 'personal_token':
        toast.success(t('modules.git.removedManualRevokeToken', { host: account.host }))
        break
      case 'forced_local':
        toast.success(t('modules.git.removedForced', { host: account.host }))
        break
      case 'provider_removed':
        toast.success(t('modules.git.removedManualRevokeProvider', { host: account.host }))
        break
      default:
        toast.success(t('modules.git.removed', { host: account.host }))
    }
  },
  onError: async (error, { account, force }) => {
    if (!force && error instanceof ApiError && error.code === 'git_revoke_failed') {
      const ok = await confirm({
        title: t('modules.git.forceRemoveTitle', { host: account.host }),
        body: t('modules.git.forceRemoveBody'),
        action: t('modules.git.forceRemoveAction'),
      })
      if (ok) remove.mutate({ account, force: true })
      return
    }
    toast.error(errorText(error))
  },
})

async function confirmRemove(account: Account) {
  if (
    await confirm({
      title: t('modules.git.removeTitle', { host: account.host }),
      body: t('modules.git.removeBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate({ account })
}
</script>

<template>
  <State
    v-if="error && !accounts"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  >
    <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
  </State>
  <div v-else-if="isPending && !accounts" class="max-w-3xl space-y-4" aria-busy="true">
    <Skeleton class="h-44 rounded-xl" />
    <Skeleton class="h-36 rounded-xl" />
  </div>
  <div v-else class="max-w-3xl space-y-4">
    <section class="border-border bg-card space-y-3 rounded-xl border p-5">
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.git.viaHosts') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.git.accountsHint') }}</p>
      </header>
      <div v-if="!providers().length" class="space-y-2">
        <p class="text-muted-foreground text-sm">{{ t('modules.git.noOAuthHosts') }}</p>
        <RouterLink
          v-if="can('settings:write')"
          :to="{ name: 'git' }"
          class="text-primary inline-block text-sm font-medium underline-offset-4 hover:underline"
        >
          {{ t('modules.git.configureHosts') }}
        </RouterLink>
      </div>
      <ul v-else class="divide-border divide-y">
        <li
          v-for="provider in providers()"
          :key="provider.name"
          class="flex flex-wrap items-center gap-3 py-2.5"
        >
          <component
            :is="markOf(provider)"
            class="text-muted-foreground size-4 shrink-0"
            aria-hidden="true"
          />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <p class="font-medium">{{ provider.title }}</p>
              <Badge v-if="through(provider.name)?.scope === 'ro'" variant="soft">
                {{ t('modules.git.scopes.ro') }}
              </Badge>
            </div>
            <p class="text-muted-foreground truncate text-xs">
              <template v-if="through(provider.name)">
                {{
                  t('modules.git.connectedAs', {
                    login: through(provider.name)!.login,
                    date: dateTime(through(provider.name)!.created_at, locale),
                  })
                }}
              </template>
              <template v-else>{{ t('modules.git.notConnected') }}</template>
            </p>
          </div>
          <Button
            v-if="through(provider.name)"
            variant="ghost"
            size="sm"
            :loading="
              remove.isPending.value &&
              remove.variables.value?.account.id === through(provider.name)!.id
            "
            @click="confirmRemove(through(provider.name)!)"
          >
            <Unlink />{{ t('modules.git.disconnect') }}
          </Button>
          <div v-else class="flex items-center gap-2">
            <OptionSelect
              v-if="provider.supports_read_only"
              :model-value="scopeOf(provider.name)"
              class="w-36"
              :aria-label="t('modules.git.scopeLabel')"
              :options="scopeOptions"
              @update:model-value="(v) => (scopeChoices[provider.name] = v as 'rw' | 'ro')"
            />
            <Button
              variant="outline"
              size="sm"
              :loading="connect.isPending.value && connect.variables.value?.name === provider.name"
              @click="go(provider.name)"
            >
              <Link2 />{{ t('modules.git.connect', { provider: provider.title }) }}
            </Button>
          </div>
        </li>
      </ul>
    </section>

    <section class="border-border bg-card space-y-3 rounded-xl border p-5">
      <header class="flex flex-wrap items-center gap-3">
        <div class="flex-1">
          <h2 class="text-base font-semibold">{{ t('modules.git.tokens') }}</h2>
          <p class="text-muted-foreground">
            {{
              providers().length ? t('modules.git.tokensHint') : t('modules.git.tokensHintNoHosts')
            }}
          </p>
        </div>
        <Button variant="outline" size="sm" @click="startAdding">
          <Plus />{{ t('modules.git.addToken') }}
        </Button>
      </header>
      <p v-if="!tokens.length" class="text-muted-foreground">{{ t('modules.git.noTokens') }}</p>
      <ul v-else class="divide-border divide-y">
        <li v-for="account in tokens" :key="account.id" class="flex items-center gap-3 py-2.5">
          <KeyRound class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <p class="truncate font-medium">{{ account.login }} · {{ account.host }}</p>
              <Badge v-if="account.scope === 'ro'" variant="soft">
                {{ t('modules.git.scopes.ro') }}
              </Badge>
            </div>
            <p class="text-muted-foreground text-xs">{{ dateTime(account.created_at, locale) }}</p>
          </div>
          <IconButton
            :label="t('common.delete')"
            :loading="remove.isPending.value && remove.variables.value?.account.id === account.id"
            @click="confirmRemove(account)"
          >
            <Trash2 />
          </IconButton>
        </li>
      </ul>
    </section>
    <p class="text-muted-foreground text-xs">{{ t('modules.git.personalOnly') }}</p>
  </div>

  <FormDialog
    v-model:open="adding"
    :title="t('modules.git.addToken')"
    :action="t('modules.git.add')"
    :loading="add.isPending.value"
    @submit="add.mutate()"
  >
    <FormField
      :label="t('modules.git.host')"
      :hint="allowInsecureHTTP ? t('modules.git.hostHint') : t('modules.git.hostHintHttps')"
    >
      <Input v-model="host" type="url" required placeholder="https://git.example.org" />
    </FormField>
    <FormField :label="t('modules.git.username')">
      <Input v-model="username" required maxlength="128" autocomplete="off" />
    </FormField>
    <FormField :label="t('modules.git.tokenLabel')" :hint="t('modules.git.tokenHint')">
      <Input v-model="secret" type="password" required autocomplete="off" />
    </FormField>
    <FormField :label="t('modules.git.scopeLabel')">
      <OptionSelect v-model="tokenScope" :options="scopeOptions" />
    </FormField>
  </FormDialog>
</template>
