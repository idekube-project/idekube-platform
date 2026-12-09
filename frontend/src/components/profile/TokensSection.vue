<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { KeySquare, Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { permissionNameValues } from '@/api/schema'
import CopyBlock from '@/components/CopyBlock.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { dateTime, relativeTime } from '@/lib/format'

type Token = Schemas['APIToken']
type PermissionName = Schemas['PermissionName']
type TokenScope = Schemas['TokenScope']
type Domain = 'workspaces' | 'volumes' | 'clusters' | 'templates' | 'teams' | 'account'
type Level = 'none' | 'read' | 'write'

const DOMAINS: Domain[] = ['workspaces', 'volumes', 'clusters', 'templates', 'teams', 'account']

const { t, locale } = useI18n()
const { me } = useMe()
const tokens = useQuery({
  ...apiQuery('/v1/users/me/tokens'),
})

const heldPermissions = computed<PermissionName[]>(() => {
  const perms = me.value?.permissions ?? []
  if (perms.includes('*')) return [...permissionNameValues]
  return permissionNameValues.filter((p) => perms.includes(p))
})

const form = reactive({
  open: false,
  name: '',
  days: 90 as number | null,
  mode: 'full' as 'full' | 'read_only' | 'custom',
  domains: {
    workspaces: 'write',
    volumes: 'write',
    clusters: 'read',
    templates: 'read',
    teams: 'read',
    account: 'read',
  } as Record<Domain, Level>,
  permissions: [] as PermissionName[],
})

function openNew() {
  Object.assign(form, {
    open: true,
    name: '',
    days: 90,
    mode: 'full',
    domains: {
      workspaces: 'write',
      volumes: 'write',
      clusters: 'read',
      templates: 'read',
      teams: 'read',
      account: 'read',
    },
    permissions: [],
  })
}

function selectedScopes(): TokenScope[] {
  if (form.mode === 'full') return []
  if (form.mode === 'read_only') {
    return DOMAINS.map((d) => `${d}:read` as TokenScope)
  }
  const out: TokenScope[] = []
  for (const domain of DOMAINS) {
    const level = form.domains[domain]
    if (level !== 'none') out.push(`${domain}:${level}` as TokenScope)
  }
  out.push(...form.permissions)
  return out
}

function togglePermission(perm: PermissionName, checked: boolean) {
  form.permissions = checked
    ? [...form.permissions, perm]
    : form.permissions.filter((p) => p !== perm)
}

const created = ref('')
const create = useAction(
  () => {
    const scopes = selectedScopes()
    return reauthenticated(() =>
      unwrap(
        api.POST('/v1/users/me/tokens', {
          body: {
            name: form.name,
            expires_in_days: form.days || null,
            ...(scopes.length ? { scopes } : {}),
          },
        }),
      ),
    ).then((result) => (created.value = result.token))
  },
  { invalidate: ['users'], done: () => (form.open = false) },
)
const remove = useAction(
  (token: Token) =>
    unwrap(
      api.DELETE('/v1/users/me/tokens/{token_id}', { params: { path: { token_id: token.id } } }),
    ),
  { invalidate: ['users'], success: ({ name }) => t('profile.tokenDeleted', { name }) },
)
async function confirmRemove(token: Token) {
  if (
    await confirm({
      title: t('profile.deleteTokenTitle', { name: token.name }),
      body: t('profile.deleteTokenBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(token)
}
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('profile.tokens') }}</h2>
        <p class="text-muted-foreground">{{ t('profile.tokensHint') }}</p>
      </div>
      <Button variant="outline" size="sm" @click="openNew"
        ><Plus />{{ t('profile.newToken') }}</Button
      >
    </header>
    <div v-if="tokens.isPending.value && !tokens.data.value" class="space-y-2" aria-busy="true">
      <Skeleton v-for="n in 2" :key="n" class="h-12 w-full rounded-md" />
    </div>
    <div v-else-if="tokens.error.value" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(tokens.error.value) }}</p>
      <Button variant="outline" size="sm" @click="tokens.refetch()">{{ t('common.retry') }}</Button>
    </div>
    <p v-else-if="!tokens.data.value?.length" class="text-muted-foreground">
      {{ t('profile.noTokens') }}
    </p>
    <ul v-else class="space-y-2">
      <li
        v-for="token in tokens.data.value"
        :key="token.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <KeySquare class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{ token.name }} <code class="text-muted-foreground text-xs">{{ token.prefix }}…</code>
          </p>
          <p class="text-muted-foreground text-xs">
            {{ token.scopes?.length ? token.scopes.join(', ') : t('profile.accessFull') }}
            ·
            {{
              token.expires_at
                ? t('profile.expires', { when: dateTime(token.expires_at, locale) })
                : t('profile.noExpiry')
            }}
            ·
            {{
              token.last_used_at
                ? t('mfa.used', { when: relativeTime(token.last_used_at, locale) })
                : t('mfa.neverUsed')
            }}
          </p>
        </div>
        <IconButton :label="t('common.delete')" @click="confirmRemove(token)"
          ><Trash2
        /></IconButton>
      </li>
    </ul>
  </section>

  <FormDialog
    v-model:open="form.open"
    :title="t('profile.newToken')"
    :action="t('profile.create')"
    :loading="create.isPending.value"
    :disabled="form.mode === 'custom' && selectedScopes().length === 0"
    @submit="create.mutate()"
  >
    <FormField :label="t('common.name')"
      ><Input
        v-model="form.name"
        required
        maxlength="128"
        :placeholder="t('profile.tokenPlaceholder')"
    /></FormField>
    <FormField :label="t('profile.tokenAccess')">
      <OptionSelect
        v-model="form.mode"
        :options="[
          { value: 'full', label: t('profile.accessFull') },
          { value: 'read_only', label: t('profile.accessReadOnly') },
          { value: 'custom', label: t('profile.accessCustom') },
        ]"
      />
    </FormField>
    <div v-if="form.mode === 'custom'" class="border-border space-y-3 rounded-lg border p-3">
      <div
        v-for="domain in DOMAINS"
        :key="domain"
        class="grid grid-cols-[1fr_9rem] items-center gap-2 text-sm"
      >
        <span>{{ t(`profile.scopeDomains.${domain}`) }}</span>
        <OptionSelect
          v-model="form.domains[domain]"
          :options="[
            { value: 'none', label: t('profile.scopeNone') },
            { value: 'read', label: t('profile.scopeRead') },
            { value: 'write', label: t('profile.scopeWrite') },
          ]"
        />
      </div>
      <div v-if="heldPermissions.length" class="border-border space-y-2 border-t pt-3">
        <p class="text-muted-foreground text-xs font-medium">
          {{ t('profile.adminPermissions') }}
        </p>
        <div class="grid max-h-36 grid-cols-2 gap-1.5 overflow-y-auto text-xs">
          <label
            v-for="perm in heldPermissions"
            :key="perm"
            class="flex items-center gap-1.5 font-mono"
          >
            <Checkbox
              :model-value="form.permissions.includes(perm)"
              @update:model-value="(v) => togglePermission(perm, v === true)"
            />
            <span>{{ perm }}</span>
          </label>
        </div>
      </div>
    </div>
    <FormField :label="t('profile.expiresIn')" :hint="t('profile.expiresHint')">
      <Input v-model="form.days" type="number" min="1" max="3650" :suffix="t('profile.days')" />
    </FormField>
  </FormDialog>

  <Modal
    :open="!!created"
    :title="t('profile.tokenCreated')"
    :description="t('profile.tokenOnce')"
    :persistent="true"
    @update:open="(open) => !open && (created = '')"
  >
    <CopyBlock :text="created" inline />
    <footer class="mt-4 flex justify-end">
      <Button @click="created = ''">{{ t('common.close') }}</Button>
    </footer>
  </Modal>
</template>
