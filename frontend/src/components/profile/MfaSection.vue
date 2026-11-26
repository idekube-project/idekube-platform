<script setup lang="ts">
import {
  startRegistration,
  type PublicKeyCredentialCreationOptionsJSON,
} from '@simplewebauthn/browser'
import { useQuery } from '@tanstack/vue-query'
import { KeyRound, Pencil, ShieldCheck, Smartphone, Trash2 } from 'lucide-vue-next'
import QRCode from 'qrcode'
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { relativeTime } from '@/lib/format'

type Key = Schemas['WebAuthnKey']

const { t, locale } = useI18n()
const { me } = useMe()
const state = useQuery({
  ...apiQuery('/v1/users/me/mfa'),
})
const invalidate: Resource[] = ['users']

const codes = ref<string[]>([])
const showCodes = (result: Schemas['RecoveryCodes']) => {
  if (result.codes.length) codes.value = result.codes
}

const totp = reactive({ open: false, secret: '', qr: '', code: '' })
const startTotp = useAction(
  () => reauthenticated(() => unwrap(api.POST('/v1/users/me/mfa/totp'))),
  {
    invalidate: [],
  },
)
async function beginTotp() {
  const setup = await startTotp.mutateAsync()
  Object.assign(totp, {
    open: true,
    secret: setup.secret,
    code: '',
    qr: await QRCode.toDataURL(setup.uri, { margin: 1, width: 200 }),
  })
}
const confirmTotp = useAction(
  () =>
    reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/mfa/totp/confirm', { body: { code: totp.code } })),
    ),
  { invalidate, success: () => t('mfa.totpOn'), done: () => (totp.open = false) },
)

const reauth = reactive({
  open: false,
  password: '',
  action: '' as 'totp' | 'key' | 'codes',
  key: undefined as Key | undefined,
})
function ask(action: 'totp' | 'key' | 'codes', key?: Key) {
  if (!me.value?.has_password) return run(action, '', key)
  Object.assign(reauth, { open: true, password: '', action, key })
}
const confirmed = useAction(
  async ({ action, password, key }: { action: string; password: string; key?: Key }) => {
    const body = { password }
    const exec = async () => {
      if (action === 'totp') await unwrap(api.POST('/v1/users/me/mfa/totp/remove', { body }))
      else if (action === 'key')
        await unwrap(
          api.POST('/v1/users/me/mfa/webauthn/{key_id}/remove', {
            params: { path: { key_id: key!.id } },
            body,
          }),
        )
      else showCodes(await unwrap(api.POST('/v1/users/me/mfa/recovery-codes', { body })))
    }
    if (!me.value?.has_password) await reauthenticated(exec)
    else await exec()
  },
  {
    invalidate,
    success: ({ action }) => t(`mfa.done.${action}`),
    done: () => (reauth.open = false),
  },
)
const run = (action: string, password: string, key?: Key) =>
  confirmed.mutate({ action, password, key })

const naming = reactive({ open: false, name: '' })
const addKey = useAction(
  async () => {
    const options = await reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/mfa/webauthn/options')),
    )
    const credential = await startRegistration({
      optionsJSON: (options as { publicKey: PublicKeyCredentialCreationOptionsJSON }).publicKey,
    })
    return reauthenticated(() =>
      unwrap(
        api.POST('/v1/users/me/mfa/webauthn', {
          body: { name: naming.name, credential: credential as unknown as Record<string, unknown> },
        }),
      ),
    ).then(showCodes)
  },
  { invalidate, success: () => t('mfa.keyAdded'), done: () => (naming.open = false) },
)

const renaming = reactive({ open: false, key: undefined as Key | undefined, name: '' })
const rename = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/users/me/mfa/webauthn/{key_id}', {
        params: { path: { key_id: renaming.key!.id } },
        body: { name: renaming.name },
      }),
    ),
  { invalidate, done: () => (renaming.open = false) },
)
</script>

<template>
  <section v-if="state.data.value" class="border-border bg-card space-y-5 rounded-xl border p-5">
    <header class="flex items-start gap-3">
      <ShieldCheck class="text-muted-foreground mt-0.5 size-5 shrink-0" aria-hidden="true" />
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('mfa.title') }}</h2>
        <p class="text-muted-foreground">{{ t('mfa.intro') }}</p>
      </div>
    </header>

    <div class="border-border flex flex-wrap items-center gap-3 border-t pt-4">
      <Smartphone class="text-muted-foreground size-4" aria-hidden="true" />
      <div class="min-w-0 flex-1">
        <p class="font-medium">{{ t('mfa.totp') }}</p>
        <p class="text-muted-foreground text-xs">{{ t('mfa.totpHint') }}</p>
      </div>
      <template v-if="state.data.value.totp">
        <Badge variant="soft">{{ t('mfa.on') }}</Badge>
        <Button variant="outline" size="sm" @click="ask('totp')">{{ t('mfa.turnOff') }}</Button>
      </template>
      <Button
        v-else
        variant="outline"
        size="sm"
        :loading="startTotp.isPending.value"
        @click="beginTotp"
        >{{ t('mfa.setUp') }}</Button
      >
    </div>

    <div class="border-border border-t pt-4">
      <div class="flex flex-wrap items-center gap-3">
        <KeyRound class="text-muted-foreground size-4" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="font-medium">{{ t('mfa.keys') }}</p>
          <p class="text-muted-foreground text-xs">{{ t('mfa.keysHint') }}</p>
        </div>
        <Button
          variant="outline"
          size="sm"
          @click="Object.assign(naming, { open: true, name: '' })"
          >{{ t('mfa.addKey') }}</Button
        >
      </div>
      <ul v-if="state.data.value.keys.length" class="mt-3 space-y-1">
        <li
          v-for="key in state.data.value.keys"
          :key="key.id"
          class="bg-muted flex items-center gap-2 rounded-md px-3 py-2"
        >
          <span class="min-w-0 flex-1 truncate font-medium">{{ key.name }}</span>
          <span class="text-muted-foreground text-xs">
            {{
              key.last_used_at
                ? t('mfa.used', { when: relativeTime(key.last_used_at, locale) })
                : t('mfa.neverUsed')
            }}
          </span>
          <IconButton
            :label="t('common.edit')"
            @click="Object.assign(renaming, { open: true, key, name: key.name })"
          >
            <Pencil />
          </IconButton>
          <IconButton :label="t('common.delete')" @click="ask('key', key)"><Trash2 /></IconButton>
        </li>
      </ul>
    </div>

    <div
      v-if="state.data.value.totp || state.data.value.keys.length"
      class="border-border flex flex-wrap items-center gap-3 border-t pt-4"
    >
      <div class="min-w-0 flex-1">
        <p class="font-medium">{{ t('mfa.recovery') }}</p>
        <p class="text-muted-foreground text-xs">
          {{ t('mfa.recoveryLeft', state.data.value.recovery_codes) }}
        </p>
      </div>
      <Button variant="outline" size="sm" @click="ask('codes')">{{ t('mfa.newCodes') }}</Button>
    </div>
  </section>

  <FormDialog
    v-model:open="totp.open"
    :title="t('mfa.setUpTotp')"
    :description="t('mfa.scan')"
    :action="t('auth.verify')"
    :loading="confirmTotp.isPending.value"
    @submit="confirmTotp.mutateAsync().then(showCodes)"
  >
    <img :src="totp.qr" alt="" class="mx-auto size-50 rounded-lg bg-white p-2" />
    <p class="text-muted-foreground text-center text-xs">{{ t('mfa.manual') }}</p>
    <code
      class="bg-muted block rounded-md p-2 text-center font-mono text-xs break-all select-all"
      >{{ totp.secret }}</code
    >
    <FormField :label="t('auth.totpCode')">
      <Input
        v-model="totp.code"
        required
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="6"
      />
    </FormField>
  </FormDialog>

  <FormDialog
    v-model:open="naming.open"
    :title="t('mfa.addKey')"
    :description="t('mfa.addKeyHint')"
    :action="t('mfa.continue')"
    :loading="addKey.isPending.value"
    @submit="addKey.mutate()"
  >
    <FormField :label="t('common.name')">
      <Input v-model="naming.name" required maxlength="64" :placeholder="t('mfa.keyPlaceholder')" />
    </FormField>
  </FormDialog>

  <FormDialog
    v-model:open="renaming.open"
    :title="t('mfa.renameKey')"
    :action="t('common.save')"
    :loading="rename.isPending.value"
    @submit="rename.mutate()"
  >
    <FormField :label="t('common.name')"
      ><Input v-model="renaming.name" required maxlength="64"
    /></FormField>
  </FormDialog>

  <FormDialog
    v-model:open="reauth.open"
    :title="t('mfa.confirmTitle')"
    :description="t('mfa.confirmBody')"
    :action="t('mfa.confirm')"
    :loading="confirmed.isPending.value"
    @submit="run(reauth.action, reauth.password, reauth.key)"
  >
    <input type="text" :value="me?.username" autocomplete="username" hidden />
    <FormField :label="t('profile.currentPassword')">
      <Input v-model="reauth.password" type="password" required autocomplete="current-password" />
    </FormField>
  </FormDialog>

  <Modal
    :open="codes.length > 0"
    :title="t('mfa.codesTitle')"
    :description="t('mfa.codesBody')"
    @update:open="(open) => !open && (codes = [])"
  >
    <ul class="bg-muted grid grid-cols-2 gap-2 rounded-lg p-4 font-mono text-sm">
      <li v-for="code in codes" :key="code" class="select-all">{{ code }}</li>
    </ul>
    <footer class="mt-4 flex justify-end">
      <Button @click="codes = []">{{ t('mfa.saved') }}</Button>
    </footer>
  </Modal>
</template>
