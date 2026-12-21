<script setup lang="ts">
import {
  startAuthentication,
  type PublicKeyCredentialRequestOptionsJSON,
} from '@simplewebauthn/browser'
import { useMutation, useQuery } from '@tanstack/vue-query'
import { LoaderCircle } from 'lucide-vue-next'
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import Segmented from '@/components/common/Segmented.vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { reauthRequest, type ReauthRequest } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { safeNext } from '@/router'

// Asks who the user is again, the ways their account has: its password, a
// code, a passkey, or its identity provider, which signs them in anew and
// sends them back here.
const { t } = useI18n()
const route = useRoute()
const open = computed(() => Boolean(reauthRequest.value))
const {
  data: options,
  isPending: optionsPending,
  error: optionsError,
  refetch: refetchOptions,
} = useQuery({
  ...apiQuery('/v1/auth/confirm'),
  enabled: open,
  staleTime: 0,
})
const { data: meta } = useQuery(metaQuery)

const formEl = useTemplateRef<HTMLFormElement>('form')
const method = ref('')
const secret = ref('')
const methods = computed(() => options.value?.methods ?? [])

function focusInput() {
  void nextTick(() => {
    if (!open.value) return
    formEl.value?.querySelector<HTMLInputElement>('input:not([type="hidden"])')?.focus()
  })
}

const isPasskeyCancelled = (err: unknown): boolean => {
  if (err instanceof DOMException) return true
  if (err instanceof Error) {
    if (err.name === 'NotAllowedError' || err.name === 'AbortError') return true
    if ('cause' in err && err.cause instanceof DOMException) return true
  }
  return false
}

const providerName = (name: string) =>
  meta.value?.auth.providers.find((p) => p.name === name)?.display_name ?? name
const label = (m: string) =>
  m.startsWith('sso:') ? providerName(m.slice(4)) : t(`reauth.methods.${m}`)

function settle(target: ReauthRequest | undefined, confirmed: boolean) {
  if (!target || reauthRequest.value !== target) return
  reauthRequest.value = undefined
  target.resolve(confirmed)
}

function cancel() {
  settle(reauthRequest.value, false)
}

const submit = useMutation({
  mutationFn: async (req: ReauthRequest) => {
    const m = method.value
    if (m.startsWith('sso:')) {
      const { url } = await unwrap(
        api.POST('/v1/auth/confirm/sso', {
          body: { provider: m.slice(4), next: safeNext(route.fullPath) },
        }),
      )
      window.location.assign(url)
      return { req, confirmed: false }
    }
    if (m === 'webauthn') {
      const started = await unwrap(api.POST('/v1/auth/confirm/webauthn'))
      const credential = await startAuthentication({
        optionsJSON: (started as { publicKey: PublicKeyCredentialRequestOptionsJSON }).publicKey,
      })
      await unwrap(
        api.POST('/v1/auth/confirm', {
          body: { method: m, credential: credential as unknown as Record<string, unknown> },
        }),
      )
      return { req, confirmed: true }
    }
    const body =
      m === 'password'
        ? { method: m as 'password', password: secret.value }
        : { method: m as 'totp' | 'recovery', code: secret.value }
    await unwrap(api.POST('/v1/auth/confirm', { body }))
    return { req, confirmed: true }
  },
  onSuccess: ({ req, confirmed }) => {
    if (confirmed) settle(req, true)
  },
  onError: (_err, req) => {
    if (reauthRequest.value === req) secret.value = ''
  },
})

function handleSubmit() {
  const req = reauthRequest.value
  if (!req || submit.isPending.value) return
  submit.mutate(req)
}

const submitError = computed(() => {
  const err = submit.error.value
  if (!err) return ''
  return isPasskeyCancelled(err) ? t('auth.passkeyCancelled') : errorText(err)
})

watch(methods, (offered) => {
  if (!offered.includes(method.value)) method.value = offered[0] ?? ''
  focusInput()
})

watch(open, (isOpen) => {
  secret.value = ''
  submit.reset()
  if (isOpen) {
    if (!methods.value.includes(method.value)) method.value = methods.value[0] ?? ''
    focusInput()
  }
})

watch(method, () => {
  secret.value = ''
  submit.reset()
  focusInput()
})
</script>

<template>
  <Dialog :open @update:open="(value) => value || cancel()">
    <!-- Above the dialog whose action asked for it, which opened first. -->
    <DialogContent class="z-[60]">
      <DialogHeader>
        <DialogTitle>{{ t('reauth.title') }}</DialogTitle>
        <DialogDescription>{{ t('reauth.body') }}</DialogDescription>
      </DialogHeader>
      <div
        v-if="optionsPending"
        class="text-muted-foreground flex items-center gap-2 py-4 text-sm"
        role="status"
      >
        <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
        {{ t('common.loading') }}
      </div>
      <div v-else-if="optionsError && !options" class="space-y-3 py-2">
        <p class="text-destructive text-sm" role="alert">
          {{ t('reauth.loadFailed') }} {{ errorText(optionsError) }}
        </p>
        <DialogFooter class="pt-2">
          <Button type="button" variant="outline" @click="cancel">
            {{ t('common.cancel') }}
          </Button>
          <Button type="button" @click="refetchOptions()">{{ t('common.retry') }}</Button>
        </DialogFooter>
      </div>
      <form v-else ref="form" class="space-y-4" @submit.prevent="handleSubmit">
        <Segmented
          v-if="methods.length > 1"
          v-model="method"
          :label="t('reauth.how')"
          :options="methods.map((value) => ({ value, label: label(value) }))"
        />
        <FormField v-if="method === 'password'" :label="t('reauth.methods.password')">
          <Input v-model="secret" type="password" autocomplete="current-password" required />
        </FormField>
        <FormField v-else-if="method === 'totp' || method === 'recovery'" :label="label(method)">
          <Input
            v-model="secret"
            :inputmode="method === 'totp' ? 'numeric' : 'text'"
            :maxlength="method === 'totp' ? 12 : 16"
            autocomplete="one-time-code"
            required
          />
        </FormField>
        <p v-else-if="method.startsWith('sso:')" class="text-muted-foreground">
          {{ t('reauth.sso', { provider: label(method) }) }}
        </p>
        <p v-else-if="!methods.length && options" class="text-muted-foreground">
          {{ t('reauth.none') }}
        </p>
        <p v-if="submitError" class="text-destructive text-sm" role="alert">
          {{ submitError }}
        </p>
        <DialogFooter class="pt-2">
          <Button type="button" variant="outline" @click="cancel">
            {{ t('common.cancel') }}
          </Button>
          <Button type="submit" :loading="submit.isPending.value" :disabled="!method">
            {{ t('reauth.confirm') }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
