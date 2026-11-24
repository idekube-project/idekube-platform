<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { GitBranch, KeyRound, Link2, Plus, Trash2, Unlink } from 'lucide-vue-next'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useModules } from '@/composables/modules'
import { toast } from '@/composables/toast'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { brandOf, mark } from '@/lib/brands'
import { dateTime } from '@/lib/format'

type Account = Schemas['AccountOut']
// What the plugin tells about the providers people may connect through.
interface Provider {
  name: string
  title: string
  kind: string
}

// A host's mark, by what it is called, else by its kind.
const markOf = (p: { title: string; kind: string }) => {
  const brand = brandOf(p.title, p.kind)
  return brand ? mark(brand) : GitBranch
}
const { t, locale } = useI18n()
const { told } = useModules()
const providers = () => told<{ providers: Provider[] }>('git')?.providers ?? []

const { data: accounts } = useQuery({
  ...apiQuery('/v1/git/accounts'),
})

// Back from a provider: say how connecting went.
const connected = useQueryParam('connected')
const failed = useQueryParam('git_error')
onMounted(() => {
  if (connected.value)
    toast.success(t('modules.git.connected', { provider: titleOf(connected.value) }))
  if (failed.value) toast.error(errorText(new ApiError(failed.value, failed.value, 400)))
  connected.value = failed.value = ''
})
const titleOf = (name: string) => providers().find((p) => p.name === name)?.title ?? name
const through = (name: string) => accounts.value?.find((a) => a.provider === name)
// Tokens, and accounts of providers no longer offered.
const tokens = computed(() =>
  (accounts.value ?? []).filter((a) => !providers().some((p) => p.name === a.provider)),
)

const connect = useAction(
  (name: string) =>
    unwrap(api.POST('/v1/git/providers/{name}/connect', { params: { path: { name } } })),
  { invalidate: [] },
)
const go = (name: string) =>
  connect.mutate(name, { onSuccess: ({ url }) => window.location.assign(url) })

const adding = ref(false)
const host = ref('')
const username = ref('')
const secret = ref('')
function startAdding() {
  host.value = username.value = secret.value = ''
  adding.value = true
}
const add = useAction(
  () =>
    unwrap(
      api.POST('/v1/git/accounts', {
        body: { url: host.value, username: username.value, token: secret.value },
      }),
    ),
  {
    invalidate: ['git'],
    success: () => t('modules.git.tokenAdded'),
    done: () => (adding.value = false),
  },
)
const remove = useAction(
  (account: Account) =>
    unwrap(
      api.DELETE('/v1/git/accounts/{account_id}', { params: { path: { account_id: account.id } } }),
    ),
  { invalidate: ['git'], success: ({ host }) => t('modules.git.removed', { host }) },
)
async function confirmRemove(account: Account) {
  if (
    await confirm({
      title: t('modules.git.removeTitle', { host: account.host }),
      body: t('modules.git.removeBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(account)
}
</script>

<template>
  <div class="max-w-3xl space-y-4">
    <section
      v-if="providers().length"
      class="border-border bg-card space-y-3 rounded-xl border p-5"
    >
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.git.viaHosts') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.git.accountsHint') }}</p>
      </header>
      <ul class="divide-border divide-y">
        <li
          v-for="provider in providers()"
          :key="provider.name"
          class="flex items-center gap-3 py-2.5"
        >
          <component
            :is="markOf(provider)"
            class="text-muted-foreground size-4 shrink-0"
            aria-hidden="true"
          />
          <div class="min-w-0 flex-1">
            <p class="font-medium">{{ provider.title }}</p>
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
            @click="confirmRemove(through(provider.name)!)"
          >
            <Unlink />{{ t('modules.git.disconnect') }}
          </Button>
          <Button
            v-else
            variant="outline"
            size="sm"
            :loading="connect.isPending.value && connect.variables.value === provider.name"
            @click="go(provider.name)"
          >
            <Link2 />{{ t('modules.git.connect', { provider: provider.title }) }}
          </Button>
        </li>
      </ul>
    </section>

    <section class="border-border bg-card space-y-3 rounded-xl border p-5">
      <header class="flex flex-wrap items-center gap-3">
        <div class="flex-1">
          <h2 class="text-base font-semibold">{{ t('modules.git.tokens') }}</h2>
          <p class="text-muted-foreground">{{ t('modules.git.tokensHint') }}</p>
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
            <p class="truncate font-medium">{{ account.login }} · {{ account.host }}</p>
            <p class="text-muted-foreground text-xs">{{ dateTime(account.created_at, locale) }}</p>
          </div>
          <IconButton :label="t('common.delete')" @click="confirmRemove(account)">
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
    <FormField :label="t('modules.git.host')" :hint="t('modules.git.hostHint')">
      <Input v-model="host" type="url" required placeholder="https://git.example.org" />
    </FormField>
    <FormField :label="t('modules.git.username')">
      <Input v-model="username" required maxlength="128" autocomplete="off" />
    </FormField>
    <FormField :label="t('modules.git.tokenLabel')" :hint="t('modules.git.tokenHint')">
      <Input v-model="secret" type="password" required autocomplete="off" />
    </FormField>
  </FormDialog>
</template>
