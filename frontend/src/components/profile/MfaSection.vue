<script setup lang="ts">
import {
  startRegistration,
  type PublicKeyCredentialCreationOptionsJSON,
} from '@simplewebauthn/browser'
import { useQuery } from '@tanstack/vue-query'
import {
  Check,
  Copy,
  Download,
  KeyRound,
  Pencil,
  ShieldCheck,
  Smartphone,
  Trash2,
} from 'lucide-vue-next'
import QRCode from 'qrcode'
import { onBeforeUnmount, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { copyText, downloadText } from '@/lib/clipboard'
import { relativeTime } from '@/lib/format'

type Key = Schemas['WebAuthnKey']

const { t, locale } = useI18n()
const { me } = useMe()
const state = useQuery({
  ...apiQuery('/v1/users/me/mfa'),
})
const invalidate: Resource[] = ['users']

const codes = ref<string[]>([])
const codesBox = ref<HTMLElement | null>(null)
const codesCopied = ref(false)
const codesStatus = ref('')
let codesTimer: ReturnType<typeof setTimeout> | undefined

const showCodes = (result: Schemas['RecoveryCodes']) => {
  if (result.codes.length) {
    codesCopied.value = false
    codesStatus.value = ''
    codes.value = result.codes
  }
}

async function copyCodes() {
  const ok = await copyText(codes.value.join('\n'), codesBox.value)
  if (codesTimer) clearTimeout(codesTimer)
  if (ok) {
    codesCopied.value = true
    codesStatus.value = t('common.copied')
    codesTimer = setTimeout(() => {
      codesCopied.value = false
      codesStatus.value = ''
    }, 2000)
  } else {
    codesCopied.value = false
    codesStatus.value = t('common.copyFailed')
    toast.error(t('common.copyFailed'))
  }
}

function downloadCodes() {
  downloadText('idekube-recovery-codes.txt', `${codes.value.join('\n')}\n`)
}

onBeforeUnmount(() => {
  if (codesTimer) clearTimeout(codesTimer)
})

const totp = reactive({ open: false, secret: '', qr: '', code: '' })
const startTotp = useAction(
  () => reauthenticated(() => unwrap(api.POST('/v1/users/me/mfa/totp'))),
  {
    invalidate: [],
  },
)
async function beginTotp() {
  try {
    const setup = await startTotp.mutateAsync()
    Object.assign(totp, {
      open: true,
      secret: setup.secret,
      code: '',
      qr: await QRCode.toDataURL(setup.uri, { margin: 1, width: 200 }),
    })
  } catch {
    // useAction handles user notification on failure.
  }
}
const confirmTotp = useAction(
  async () => {
    const result = await reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/mfa/totp/confirm', { body: { code: totp.code } })),
    )
    showCodes(result)
    return result
  },
  { invalidate, success: () => t('mfa.totpOn'), done: () => (totp.open = false) },
)

const reauth = reactive({
  open: false,
  password: '',
  action: '' as 'totp' | 'key' | 'codes',
  key: undefined as Key | undefined,
})
async function ask(action: 'totp' | 'key' | 'codes', key?: Key) {
  const current = state.data.value
  const totpOn = !!current?.totp
  const keyCount = current?.keys.length ?? 0

  let approved = false
  if (action === 'totp') {
    const isLast = keyCount === 0
    approved = await confirm({
      title: t('mfa.disableTotpTitle'),
      body: t(isLast ? 'mfa.disableTotpLastBody' : 'mfa.disableTotpBody'),
      action: t('mfa.turnOff'),
    })
  } else if (action === 'key' && key) {
    const isLast = !totpOn && keyCount <= 1
    approved = await confirm({
      title: t('mfa.removeKeyTitle', { name: key.name }),
      body: t(isLast ? 'mfa.removeLastKeyBody' : 'mfa.removeKeyBody'),
      action: t('common.remove'),
    })
  } else if (action === 'codes') {
    approved = await confirm({
      title: t('mfa.renewCodesTitle'),
      body: t('mfa.renewCodesBody'),
      action: t('mfa.renewAction'),
    })
  }
  if (!approved) return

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
  <section class="border-border bg-card space-y-5 rounded-xl border p-5">
    <header class="flex items-start gap-3">
      <ShieldCheck class="text-muted-foreground mt-0.5 size-5 shrink-0" aria-hidden="true" />
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('mfa.title') }}</h2>
        <p class="text-muted-foreground">{{ t('mfa.intro') }}</p>
      </div>
    </header>

    <div
      v-if="state.isPending.value && !state.data.value"
      class="border-border space-y-4 border-t pt-4"
      aria-busy="true"
    >
      <div v-for="n in 2" :key="n" class="flex items-center justify-between gap-3">
        <div class="flex-1 space-y-1.5">
          <Skeleton class="h-4 w-36" />
          <Skeleton class="h-3 w-56" />
        </div>
        <Skeleton class="h-8 w-20" />
      </div>
    </div>

    <div
      v-else-if="state.error.value"
      class="border-border flex flex-wrap items-center gap-3 border-t pt-4 text-sm"
    >
      <p class="text-destructive flex-1">{{ errorText(state.error.value) }}</p>
      <Button variant="outline" size="sm" @click="state.refetch()">{{ t('common.retry') }}</Button>
    </div>

    <template v-else-if="state.data.value">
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
            <IconButton :label="t('common.delete')" @click="ask('key', key)">
              <Trash2 />
            </IconButton>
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
    </template>
  </section>

  <FormDialog
    v-model:open="totp.open"
    :title="t('mfa.setUpTotp')"
    :description="t('mfa.scan')"
    :action="t('auth.verify')"
    :loading="confirmTotp.isPending.value"
    @submit="confirmTotp.mutate()"
  >
    <img :src="totp.qr" alt="" class="mx-auto size-50 rounded-lg bg-white p-2" />
    <p class="text-muted-foreground text-center text-xs">{{ t('mfa.manual') }}</p>
    <CopyBlock :text="totp.secret" inline />
    <FormField :label="t('auth.totpCode')">
      <Input
        v-model="totp.code"
        required
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="12"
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
    :persistent="true"
    @update:open="(open) => !open && (codes = [])"
  >
    <div ref="codesBox" class="space-y-4">
      <ul class="bg-muted grid grid-cols-2 gap-2 rounded-lg p-4 font-mono text-sm">
        <li v-for="code in codes" :key="code" class="select-all">{{ code }}</li>
      </ul>
      <footer class="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" @click="copyCodes">
          <Check v-if="codesCopied" class="text-primary" /><Copy v-else />
          {{ codesCopied ? t('common.copied') : t('mfa.copyCodes') }}
        </Button>
        <Button variant="outline" size="sm" @click="downloadCodes">
          <Download />{{ t('mfa.downloadCodes') }}
        </Button>
        <span class="sr-only" aria-live="polite">{{ codesStatus }}</span>
        <Button class="ml-auto" @click="codes = []">{{ t('mfa.saved') }}</Button>
      </footer>
    </div>
  </Modal>
</template>
