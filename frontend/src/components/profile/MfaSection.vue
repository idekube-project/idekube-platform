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
import { ref } from 'vue'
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
import { useClipboardFeedback } from '@/composables/clipboard'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { downloadText } from '@/lib/clipboard'
import { relativeTime } from '@/lib/format'

type Key = Schemas['WebAuthnKey']
type ReauthAction = 'totp' | 'key' | 'codes'
type MfaModal =
  | { kind: 'none' }
  | { kind: 'totp'; secret: string; qr: string; code: string }
  | { kind: 'add_key'; name: string }
  | { kind: 'rename_key'; key: Key; name: string }
  | { kind: 'reauth'; action: ReauthAction; password: string; key?: Key }
  | { kind: 'codes'; codes: string[] }

const { t, locale } = useI18n()
const { me } = useMe()
const state = useQuery({
  ...apiQuery('/v1/users/me/mfa'),
})
const invalidate: Resource[] = ['users']

const modal = ref<MfaModal>({ kind: 'none' })
const codesBox = ref<HTMLElement | null>(null)
const {
  copied: codesCopied,
  announcement: codesStatus,
  copy: copyClipboard,
  reset: resetClipboard,
} = useClipboardFeedback()

function closeModal() {
  resetClipboard()
  modal.value = { kind: 'none' }
}

function showCodes(result: Schemas['RecoveryCodes']) {
  if (result.codes.length) {
    resetClipboard()
    modal.value = { kind: 'codes', codes: result.codes }
  } else {
    closeModal()
  }
}

function copyCodes() {
  if (modal.value.kind !== 'codes') return
  void copyClipboard(modal.value.codes.join('\n'), { container: codesBox.value })
}

function downloadCodes() {
  if (modal.value.kind !== 'codes') return
  downloadText('idekube-recovery-codes.txt', `${modal.value.codes.join('\n')}\n`)
}

const startTotp = useAction(
  () => reauthenticated(() => unwrap(api.POST('/v1/users/me/mfa/totp'))),
  {
    invalidate: [],
  },
)
async function beginTotp() {
  try {
    const setup = await startTotp.mutateAsync()
    const qr = await QRCode.toDataURL(setup.uri, { margin: 1, width: 200 })
    modal.value = { kind: 'totp', secret: setup.secret, qr, code: '' }
  } catch {
    // useAction handles user notification on failure.
  }
}
const confirmTotp = useAction(
  async (code: string) => {
    const result = await reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/mfa/totp/confirm', { body: { code } })),
    )
    showCodes(result)
    return result
  },
  {
    invalidate,
    success: () => t('mfa.totpOn'),
  },
)

async function ask(action: ReauthAction, key?: Key) {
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
  modal.value = { kind: 'reauth', action, password: '', key }
}
const confirmed = useAction(
  async ({
    action,
    password,
    key,
  }: {
    action: ReauthAction
    password: string
    key?: Key
  }): Promise<void> => {
    const body = { password }
    const exec = async (): Promise<Schemas['RecoveryCodes'] | undefined> => {
      if (action === 'totp') {
        await unwrap(api.POST('/v1/users/me/mfa/totp/remove', { body }))
        return undefined
      }
      if (action === 'key') {
        await unwrap(
          api.POST('/v1/users/me/mfa/webauthn/{key_id}/remove', {
            params: { path: { key_id: key!.id } },
            body,
          }),
        )
        return undefined
      }
      return unwrap(api.POST('/v1/users/me/mfa/recovery-codes', { body }))
    }
    const result = !me.value?.has_password ? await reauthenticated(exec) : await exec()
    if (result) showCodes(result)
    else closeModal()
  },
  {
    invalidate,
    success: ({ action }) => t(`mfa.done.${action}`),
  },
)
const run = (action: ReauthAction, password: string, key?: Key) =>
  confirmed.mutate({ action, password, key })

const addKey = useAction(
  async (name: string) => {
    const options = await reauthenticated(() =>
      unwrap(api.POST('/v1/users/me/mfa/webauthn/options')),
    )
    const credential = await startRegistration({
      optionsJSON: (options as { publicKey: PublicKeyCredentialCreationOptionsJSON }).publicKey,
    })
    const result = await reauthenticated(() =>
      unwrap(
        api.POST('/v1/users/me/mfa/webauthn', {
          body: { name, credential: credential as unknown as Record<string, unknown> },
        }),
      ),
    )
    showCodes(result)
    return result
  },
  {
    invalidate,
    success: () => t('mfa.keyAdded'),
  },
)

const rename = useAction(
  ({ keyId, name }: { keyId: string; name: string }) =>
    unwrap(
      api.PATCH('/v1/users/me/mfa/webauthn/{key_id}', {
        params: { path: { key_id: keyId } },
        body: { name },
      }),
    ),
  { invalidate, done: closeModal },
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
          <Button variant="outline" size="sm" @click="modal = { kind: 'add_key', name: '' }">{{
            t('mfa.addKey')
          }}</Button>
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
              @click="modal = { kind: 'rename_key', key, name: key.name }"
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
    :open="modal.kind === 'totp'"
    :title="t('mfa.setUpTotp')"
    :description="t('mfa.scan')"
    :action="t('auth.verify')"
    :loading="confirmTotp.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="modal.kind === 'totp' && confirmTotp.mutate(modal.code)"
  >
    <template v-if="modal.kind === 'totp'">
      <img :src="modal.qr" alt="" class="mx-auto size-50 rounded-lg bg-white p-2" />
      <p class="text-muted-foreground text-center text-xs">{{ t('mfa.manual') }}</p>
      <CopyBlock :text="modal.secret" inline />
      <FormField :label="t('auth.totpCode')">
        <Input
          v-model="modal.code"
          required
          inputmode="numeric"
          autocomplete="one-time-code"
          maxlength="12"
        />
      </FormField>
    </template>
  </FormDialog>

  <FormDialog
    :open="modal.kind === 'add_key'"
    :title="t('mfa.addKey')"
    :description="t('mfa.addKeyHint')"
    :action="t('mfa.continue')"
    :loading="addKey.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="modal.kind === 'add_key' && addKey.mutate(modal.name)"
  >
    <FormField v-if="modal.kind === 'add_key'" :label="t('common.name')">
      <Input v-model="modal.name" required maxlength="64" :placeholder="t('mfa.keyPlaceholder')" />
    </FormField>
  </FormDialog>

  <FormDialog
    :open="modal.kind === 'rename_key'"
    :title="t('mfa.renameKey')"
    :action="t('common.save')"
    :loading="rename.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="
      modal.kind === 'rename_key' && rename.mutate({ keyId: modal.key.id, name: modal.name })
    "
  >
    <FormField v-if="modal.kind === 'rename_key'" :label="t('common.name')"
      ><Input v-model="modal.name" required maxlength="64"
    /></FormField>
  </FormDialog>

  <FormDialog
    :open="modal.kind === 'reauth'"
    :title="t('mfa.confirmTitle')"
    :description="t('mfa.confirmBody')"
    :action="t('mfa.confirm')"
    :loading="confirmed.isPending.value"
    @update:open="(open) => !open && closeModal()"
    @submit="modal.kind === 'reauth' && run(modal.action, modal.password, modal.key)"
  >
    <template v-if="modal.kind === 'reauth'">
      <input type="text" :value="me?.username" autocomplete="username" hidden />
      <FormField :label="t('profile.currentPassword')">
        <Input v-model="modal.password" type="password" required autocomplete="current-password" />
      </FormField>
    </template>
  </FormDialog>

  <Modal
    :open="modal.kind === 'codes'"
    :title="t('mfa.codesTitle')"
    :description="t('mfa.codesBody')"
    :persistent="true"
    @update:open="(open) => !open && closeModal()"
  >
    <div v-if="modal.kind === 'codes'" ref="codesBox" class="space-y-4">
      <ul class="bg-muted grid grid-cols-2 gap-2 rounded-lg p-4 font-mono text-sm">
        <li v-for="code in modal.codes" :key="code" class="select-all">{{ code }}</li>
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
        <Button class="ml-auto" @click="closeModal">{{ t('mfa.saved') }}</Button>
      </footer>
    </div>
  </Modal>
</template>
