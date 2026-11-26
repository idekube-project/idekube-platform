<script setup lang="ts">
import {
  startAuthentication,
  type PublicKeyCredentialRequestOptionsJSON,
} from '@simplewebauthn/browser'
import { useMutation, useQuery } from '@tanstack/vue-query'
import { CircleAlert, KeyRound, Megaphone } from 'lucide-vue-next'
import { computed, reactive, ref, useTemplateRef, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { accounts, setTokens, signedIn, switchTo } from '@/api/auth'
import Avatar from '@/components/profile/Avatar.vue'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import AuthShell from '@/components/AuthShell.vue'
import Captcha from '@/components/Captcha.vue'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import { errorText } from '@/i18n/errors'
import { brandOf, mark } from '@/lib/brands'
import { safeNext } from '@/router'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const { data: meta } = useQuery(metaQuery)

const next = computed(() => safeNext(route.query.next))
watchEffect(() => signedIn.value && router.replace(next.value))

const credentials = reactive({ username: '', password: '', captcha: '' })
// Human verification is shown always, or once the server asks for it after failed attempts.
const asked = ref(false)
const captcha = useTemplateRef<InstanceType<typeof Captcha>>('captcha')
const challenged = computed(
  () =>
    meta.value?.auth.captcha.provider !== 'off' &&
    (meta.value?.auth.captcha.mode === 'always' ||
      (meta.value?.auth.captcha.mode === 'failures' && asked.value)),
)
const captchaFailed = ref(false)
const challenge = ref<Schemas['MFAChallenge']>()
const login = useMutation({
  mutationFn: () => unwrap(api.POST('/v1/auth/login', { body: credentials })),
  onError: (failure) => {
    if (failure instanceof ApiError && failure.code.startsWith('captcha_')) asked.value = true
  },
  // A token is good for one attempt.
  onSettled: () => captcha.value?.reset(),
  onSuccess: (result) => {
    if (result.tokens) setTokens(result.tokens)
    else {
      challenge.value = result.mfa ?? undefined
      factor.method = methods.value.includes('totp') ? 'totp' : 'recovery'
    }
  },
})

const factor = reactive({ method: 'totp' as 'totp' | 'recovery', code: '' })
const methods = computed(() => challenge.value?.methods ?? [])
const verify = useMutation({
  mutationFn: () =>
    unwrap(
      api.POST('/v1/auth/mfa/verify', {
        body: { ticket: challenge.value!.ticket, method: factor.method, code: factor.code },
      }),
    ),
  onSuccess: setTokens,
  onError: () => (factor.code = ''),
})
const passkey = useMutation({
  mutationFn: async () => {
    const ticket = challenge.value!.ticket
    const options = await unwrap(api.POST('/v1/auth/mfa/webauthn/options', { body: { ticket } }))
    const credential = await startAuthentication({
      optionsJSON: (options as { publicKey: PublicKeyCredentialRequestOptionsJSON }).publicKey,
    })
    return unwrap(
      api.POST('/v1/auth/mfa/webauthn/verify', {
        body: { ticket, credential: credential as unknown as Record<string, unknown> },
      }),
    )
  },
  onSuccess: setTokens,
})
function restart() {
  challenge.value = undefined
  credentials.password = ''
  Object.assign(factor, { method: 'totp', code: '' })
}

const showPassword = computed(() => meta.value?.auth.password_login || route.query.local === '1')
const error = computed(() => {
  const failure = login.error.value ?? verify.error.value ?? passkey.error.value
  if (failure)
    return failure instanceof DOMException ? t('auth.passkeyCancelled') : errorText(failure)
  const code = route.query.error
  if (typeof code !== 'string') return ''
  return te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code })
})

// The accounts signed in in this browser, waiting to be switched back to.
const waiting = computed(() => accounts.value.filter((a) => a.refresh))

const providerUrl = (name: string) =>
  `/v1/auth/oidc/${encodeURIComponent(name)}/login?next=${encodeURIComponent(next.value)}`
</script>

<template>
  <AuthShell :title="t('auth.title', { site: meta?.system.site_name })">
    <p
      v-if="meta?.system.announcement"
      class="bg-info/10 text-info mt-5 flex items-start gap-2.5 rounded-lg p-3"
    >
      <Megaphone class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span class="whitespace-pre-line">{{ meta.system.announcement }}</span>
    </p>
    <section v-if="waiting.length && !challenge" class="mt-5 space-y-2">
      <h2 class="text-muted-foreground text-xs font-medium">{{ t('auth.accounts.continue') }}</h2>
      <button
        v-for="a in waiting"
        :key="a.id"
        type="button"
        class="border-input bg-card hover:bg-accent flex w-full items-center gap-3 rounded-md border px-3 py-2 text-left transition-colors"
        @click="switchTo(a.id, next)"
      >
        <Avatar :name="a.username" :url="a.avatar" />
        <span class="grid min-w-0 leading-tight">
          <span class="truncate text-sm font-medium">{{ a.name }}</span>
          <span class="text-muted-foreground truncate text-xs">@{{ a.username }}</span>
        </span>
      </button>
    </section>
    <p
      v-if="error"
      role="alert"
      class="bg-destructive/10 text-destructive mt-5 flex items-start gap-2.5 rounded-lg p-3"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      {{ error }}
    </p>

    <div v-if="challenge" class="mt-6 space-y-4">
      <p class="text-muted-foreground">{{ t('auth.secondFactor') }}</p>
      <Button
        v-if="methods.includes('webauthn')"
        class="w-full"
        :loading="passkey.isPending.value"
        @click="passkey.mutate()"
      >
        <KeyRound />{{ t('auth.usePasskey') }}
      </Button>
      <form
        v-if="methods.includes('totp') || methods.includes('recovery')"
        class="space-y-4"
        @submit.prevent="verify.mutate()"
      >
        <FormField :label="factor.method === 'totp' ? t('auth.totpCode') : t('auth.recoveryCode')">
          <Input
            v-model="factor.code"
            required
            autofocus
            :inputmode="factor.method === 'totp' ? 'numeric' : 'text'"
            autocomplete="one-time-code"
            :maxlength="factor.method === 'totp' ? 6 : 16"
          />
        </FormField>
        <Button
          type="submit"
          :variant="methods.includes('webauthn') ? 'outline' : 'default'"
          class="w-full"
          :loading="verify.isPending.value"
        >
          {{ t('auth.verify') }}
        </Button>
      </form>
      <div class="flex justify-between text-xs">
        <button
          v-if="methods.includes('recovery') && methods.includes('totp')"
          type="button"
          class="text-primary font-medium"
          @click="
            Object.assign(factor, {
              method: factor.method === 'totp' ? 'recovery' : 'totp',
              code: '',
            })
          "
        >
          {{ factor.method === 'totp' ? t('auth.useRecovery') : t('auth.useTotp') }}
        </button>
        <button type="button" class="text-muted-foreground ml-auto" @click="restart">
          {{ t('auth.back') }}
        </button>
      </div>
    </div>

    <form v-else-if="showPassword" class="mt-6 space-y-4" @submit.prevent="login.mutate()">
      <FormField :label="t('user.username')">
        <Input v-model="credentials.username" required autofocus autocomplete="username" />
      </FormField>
      <FormField :label="t('user.password')">
        <Input
          v-model="credentials.password"
          type="password"
          required
          autocomplete="current-password"
        />
      </FormField>
      <template v-if="challenged && meta">
        <Captcha
          ref="captcha"
          v-model="credentials.captcha"
          :provider="meta.auth.captcha.provider"
          :site-key="meta.auth.captcha.site_key"
          action="login"
          @failed="captchaFailed = true"
        />
        <p v-if="captchaFailed" class="text-destructive text-xs">
          {{ t('auth.challengeFailed') }}
        </p>
      </template>
      <Button
        type="submit"
        class="w-full"
        :loading="login.isPending.value"
        :disabled="challenged && !credentials.captcha"
      >
        {{ t('auth.signIn') }}
      </Button>
      <RouterLink
        v-if="meta?.auth.password_reset"
        to="/forgot-password"
        class="text-muted-foreground hover:text-foreground block text-center text-sm"
      >
        {{ t('auth.forgotPassword') }}
      </RouterLink>
    </form>

    <div v-if="meta?.auth.providers.length && !challenge" class="mt-6 space-y-2">
      <p v-if="showPassword" class="text-muted-foreground flex items-center gap-3 text-xs">
        <span class="bg-border h-px flex-1" />{{ t('auth.or')
        }}<span class="bg-border h-px flex-1" />
      </p>
      <a
        v-for="provider in meta.auth.providers"
        :key="provider.name"
        :href="providerUrl(provider.name)"
        class="border-input bg-card hover:bg-accent flex h-9 items-center justify-center gap-2 rounded-md border text-sm font-medium transition-colors"
      >
        <component
          :is="mark(brandOf(provider.display_name, provider.name)!)"
          v-if="brandOf(provider.display_name, provider.name)"
          class="size-4"
        />
        {{ t('auth.continueWith', { provider: provider.display_name || provider.name }) }}
      </a>
    </div>
  </AuthShell>
</template>
